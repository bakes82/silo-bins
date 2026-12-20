import {
  Bell,
  CheckCheck,
  CheckCircle2,
  Clock,
  Inbox,
  Loader2,
  SlidersHorizontal,
} from "lucide-react";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { SegmentedTabs, type SegmentedTabItem } from "@/components/ui/segmented-tabs";
import { Switch } from "@/components/ui/switch";
import { formatRelativeTime } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type { InAppNotification, NotificationPreferences } from "@/types";

interface NotificationBellProps {
  binId?: string;
  onOpenBinApprovals?: (binId: string) => void;
  compact?: boolean;
  className?: string;
}

const DEFAULT_PREFS: NotificationPreferences = {
  in_app_approvals: true,
  request_outcomes: true,
  quiet_hours_active: false,
  quiet_hours_start: "22:00",
  quiet_hours_end: "07:00",
  show_title_preview: false,
};

export function NotificationBell({
  binId,
  onOpenBinApprovals,
  compact = false,
  className,
}: NotificationBellProps) {
  const { terms } = useTerms();
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<"feed" | "prefs">("feed");
  const [items, setItems] = useState<InAppNotification[]>([]);
  const [unreadCount, setUnreadCount] = useState(0);
  const [loading, setLoading] = useState(false);
  const [markingAll, setMarkingAll] = useState(false);

  const [prefs, setPrefs] = useState<NotificationPreferences>(DEFAULT_PREFS);
  const [prefsLoading, setPrefsLoading] = useState(false);
  const [prefsSaving, setPrefsSaving] = useState(false);

  const loadFeed = useCallback(
    async (quiet = true) => {
      if (!quiet) setLoading(true);
      try {
        const res = await api.listMyNotifications({ binId: binId || undefined });
        setItems(res.items ?? []);
        setUnreadCount(res.unread_count ?? 0);
      } catch {
        // Best-effort polling; never break parent UI
      } finally {
        if (!quiet) setLoading(false);
      }
    },
    [binId],
  );

  // Initial fetch + gentle 30s refresh while visible
  useEffect(() => {
    void loadFeed(true);
    const id = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void loadFeed(true);
      }
    }, 30_000);
    return () => window.clearInterval(id);
  }, [loadFeed]);

  // Refresh immediately when dialog opens
  useEffect(() => {
    if (!open) return;
    void loadFeed(false);
    setPrefsLoading(true);
    api
      .getNotificationPreferences()
      .then((p) => setPrefs({ ...DEFAULT_PREFS, ...p }))
      .catch(() => {
        // keep defaults
      })
      .finally(() => setPrefsLoading(false));
  }, [open, loadFeed]);

  async function handleMarkRead(notif: InAppNotification) {
    try {
      await api.markNotificationRead(notif.id);
      setItems((prev) =>
        prev.map((n) => (n.id === notif.id ? { ...n, read_at: new Date().toISOString() } : n)),
      );
      setUnreadCount((c) => Math.max(0, c - 1));
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not mark notification read."));
    }
  }

  async function handleMarkAllRead() {
    setMarkingAll(true);
    try {
      await api.markAllNotificationsRead(binId || undefined);
      const nowIso = new Date().toISOString();
      setItems((prev) => prev.map((n) => (n.read_at ? n : { ...n, read_at: nowIso })));
      setUnreadCount(0);
      toast.success("All notifications marked as read.");
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to mark all as read."));
    } finally {
      setMarkingAll(false);
    }
  }

  async function handleSavePrefs(e: React.FormEvent) {
    e.preventDefault();
    setPrefsSaving(true);
    try {
      const saved = await api.updateNotificationPreferences(prefs);
      setPrefs({ ...DEFAULT_PREFS, ...saved });
      toast.success("Notification preferences saved.");
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save notification preferences."));
    } finally {
      setPrefsSaving(false);
    }
  }

  const tabs: ReadonlyArray<SegmentedTabItem<"feed" | "prefs">> = [
    {
      value: "feed",
      label: "Alerts",
      icon: Inbox,
      badge: unreadCount > 0 ? unreadCount : undefined,
      badgeVariant: "primary",
    },
    {
      value: "prefs",
      label: "Preferences",
      icon: SlidersHorizontal,
    },
  ];

  return (
    <>
      <Button
        type="button"
        variant={compact ? "ghost" : "outline"}
        size={compact ? "icon-sm" : "sm"}
        onClick={() => setOpen(true)}
        aria-label={
          unreadCount > 0
            ? `${terms.group_singular} notifications (${unreadCount} unread)`
            : `${terms.group_singular} notifications`
        }
        className={cn("relative", className)}
      >
        <Bell className="h-4 w-4" />
        {!compact && <span>Alerts</span>}
        {unreadCount > 0 && (
          <span className="bg-primary text-primary-foreground absolute -top-1 -end-1 flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-[0.625rem] font-bold tabular-nums">
            {unreadCount > 99 ? "99+" : unreadCount}
          </span>
        )}
      </Button>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Bell className="text-primary h-5 w-5" />
              {terms.group_singular} Notifications
            </DialogTitle>
            <DialogDescription>
              In-app approval alerts and request outcomes — no webhooks or external setup required.
            </DialogDescription>
          </DialogHeader>

          <div className="flex flex-wrap items-center justify-between gap-2">
            <SegmentedTabs
              items={tabs}
              value={tab}
              onValueChange={setTab}
              ariaLabel="Notification sections"
            />
            {tab === "feed" && unreadCount > 0 && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                disabled={markingAll}
                onClick={() => void handleMarkAllRead()}
              >
                <CheckCheck className="h-3.5 w-3.5" />
                Mark all read
              </Button>
            )}
          </div>

          {tab === "feed" ? (
            <div className="flex max-h-[55dvh] flex-col gap-2 overflow-y-auto py-1">
              {loading && items.length === 0 ? (
                <div className="text-muted-foreground flex items-center justify-center gap-2 py-8 text-sm">
                  <Loader2 className="h-4 w-4 animate-spin" />
                  Loading notifications...
                </div>
              ) : items.length === 0 ? (
                <div className="border-border bg-surface/40 flex flex-col items-center gap-1.5 rounded-xl border border-dashed px-4 py-8 text-center">
                  <CheckCircle2 className="text-muted-foreground h-6 w-6" />
                  <p className="text-sm font-medium">You&apos;re all caught up</p>
                  <p className="text-muted-foreground text-xs">
                    New approval requests and outcomes will appear right here automatically.
                  </p>
                </div>
              ) : (
                items.map((n) => {
                  const unread = !n.read_at;
                  return (
                    <div
                      key={n.id}
                      className={cn(
                        "border-border flex flex-col gap-1.5 rounded-xl border p-3 transition-colors",
                        unread ? "border-primary/35 bg-primary/6" : "bg-surface/40",
                      )}
                    >
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="text-sm font-semibold">{n.title}</span>
                            {unread && (
                              <Badge variant="default" className="px-1.5 py-0 text-[0.6rem]">
                                New
                              </Badge>
                            )}
                            {n.bin_name && (
                              <Badge variant="outline" className="px-1.5 py-0 text-[0.6rem]">
                                {n.bin_name}
                              </Badge>
                            )}
                          </div>
                          <p className="text-muted-foreground mt-0.5 text-xs leading-relaxed">
                            {n.body}
                          </p>
                        </div>
                        <span className="text-muted-foreground shrink-0 text-[0.68rem]">
                          {formatRelativeTime(n.created_at)}
                        </span>
                      </div>
                      <div className="flex flex-wrap items-center justify-end gap-2 pt-0.5">
                        {n.category === "approval_needed" && onOpenBinApprovals && n.bin_id && (
                          <Button
                            type="button"
                            size="xs"
                            variant="secondary"
                            onClick={() => {
                              if (unread) void handleMarkRead(n);
                              setOpen(false);
                              onOpenBinApprovals(n.bin_id);
                            }}
                          >
                            Review in {terms.approval_inbox}
                          </Button>
                        )}
                        {unread && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            onClick={() => void handleMarkRead(n)}
                          >
                            Mark read
                          </Button>
                        )}
                      </div>
                    </div>
                  );
                })
              )}
            </div>
          ) : (
            <form onSubmit={(e) => void handleSavePrefs(e)} className="flex flex-col gap-4 py-1">
              {prefsLoading ? (
                <div className="text-muted-foreground flex items-center gap-2 py-4 text-xs">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  Loading preferences...
                </div>
              ) : (
                <>
                  <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-3.5">
                    <div className="flex items-start gap-2.5">
                      <Switch
                        id="notif-pref-approvals"
                        checked={prefs.in_app_approvals}
                        onCheckedChange={(v) =>
                          setPrefs((prev) => ({ ...prev, in_app_approvals: v }))
                        }
                        className="mt-0.5"
                      />
                      <div className="min-w-0">
                        <Label htmlFor="notif-pref-approvals" className="cursor-pointer font-medium">
                          In-app approval alerts
                        </Label>
                        <p className="text-muted-foreground text-xs">
                          Alert me when a member asks for extra time or a title pass.
                        </p>
                      </div>
                    </div>

                    <div className="flex items-start gap-2.5">
                      <Switch
                        id="notif-pref-outcomes"
                        checked={prefs.request_outcomes}
                        onCheckedChange={(v) =>
                          setPrefs((prev) => ({ ...prev, request_outcomes: v }))
                        }
                        className="mt-0.5"
                      />
                      <div className="min-w-0">
                        <Label htmlFor="notif-pref-outcomes" className="cursor-pointer font-medium">
                          Request outcome alerts
                        </Label>
                        <p className="text-muted-foreground text-xs">
                          Notify me when my own requests are approved, pre-approved, or declined.
                        </p>
                      </div>
                    </div>

                    <div className="flex items-start gap-2.5">
                      <Switch
                        id="notif-pref-titles"
                        checked={Boolean(prefs.show_title_preview)}
                        onCheckedChange={(v) =>
                          setPrefs((prev) => ({ ...prev, show_title_preview: v }))
                        }
                        className="mt-0.5"
                      />
                      <div className="min-w-0">
                        <Label htmlFor="notif-pref-titles" className="cursor-pointer font-medium">
                          Show media titles in short previews
                        </Label>
                        <p className="text-muted-foreground text-xs">
                          Off by default so specific movie or show titles stay private on shared
                          screens.
                        </p>
                      </div>
                    </div>
                  </div>

                  <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-3.5">
                    <div className="flex items-center gap-2.5">
                      <Switch
                        id="notif-pref-quiet"
                        checked={prefs.quiet_hours_active}
                        onCheckedChange={(v) =>
                          setPrefs((prev) => ({ ...prev, quiet_hours_active: v }))
                        }
                      />
                      <Label
                        htmlFor="notif-pref-quiet"
                        className="flex cursor-pointer items-center gap-1.5 font-medium"
                      >
                        <Clock className="h-3.5 w-3.5" />
                        Quiet hours
                      </Label>
                    </div>
                    {prefs.quiet_hours_active && (
                      <div className="grid grid-cols-2 gap-3">
                        <div className="flex flex-col gap-1.5">
                          <Label htmlFor="notif-quiet-start" className="text-xs">
                            Start
                          </Label>
                          <Input
                            id="notif-quiet-start"
                            type="time"
                            value={prefs.quiet_hours_start || "22:00"}
                            onChange={(e) =>
                              setPrefs((prev) => ({ ...prev, quiet_hours_start: e.target.value }))
                            }
                          />
                        </div>
                        <div className="flex flex-col gap-1.5">
                          <Label htmlFor="notif-quiet-end" className="text-xs">
                            End
                          </Label>
                          <Input
                            id="notif-quiet-end"
                            type="time"
                            value={prefs.quiet_hours_end || "07:00"}
                            onChange={(e) =>
                              setPrefs((prev) => ({ ...prev, quiet_hours_end: e.target.value }))
                            }
                          />
                        </div>
                      </div>
                    )}
                  </div>

                  <DialogFooter>
                    <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                      Close
                    </Button>
                    <Button type="submit" disabled={prefsSaving}>
                      {prefsSaving ? "Saving..." : "Save Preferences"}
                    </Button>
                  </DialogFooter>
                </>
              )}
            </form>
          )}

          {tab === "feed" && (
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                Close
              </Button>
            </DialogFooter>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}
