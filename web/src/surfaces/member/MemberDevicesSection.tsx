import {
  AlertTriangle,
  Info,
  Laptop,
  Loader2,
  LogOut,
  MonitorSmartphone,
  Pause,
  Play,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Square,
  Tag,
  Tv,
  Globe,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage, isAbortError } from "@/api";
import { EmptyPanel, ErrorBanner, LoadingView } from "@/components/StateScreens";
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
import { formatDateTime, formatRelativeTime } from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import type {
  MemberActivePlaybackItem,
  MemberDevicesView,
  MemberKnownDeviceItem,
  MemberLoginSessionItem,
} from "@/types";

interface MemberDevicesSectionProps {
  profileKey: string;
  onStatusChanged?: () => void;
}

function deviceCategoryIcon(category: string) {
  switch (category) {
    case "tv_living_room":
      return Tv;
    case "mobile_tablet":
      return Smartphone;
    case "desktop":
      return Laptop;
    default:
      return Globe;
  }
}

export function MemberDevicesSection({
  profileKey,
  onStatusChanged,
}: MemberDevicesSectionProps) {
  const { hasCap } = useServerCapabilities();
  const canSessionsSummary = hasCap("monitor_read") || hasCap("sessions_summary");
  const canSessionsControl = hasCap("sessions_control");
  const [data, setData] = useState<MemberDevicesView | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [limit, setLimit] = useState(25);

  const [stoppingSessionId, setStoppingSessionId] = useState<string | null>(null);
  const [forgettingKey, setForgettingKey] = useState<string | null>(null);

  // Explicit sign-out confirmation modal (NEVER closes on outside click/Escape)
  const [signOutConfirm, setSignOutConfirm] = useState<
    | { mode: "single"; session: MemberLoginSessionItem }
    | { mode: "others"; count: number }
    | null
  >(null);
  const [signOutBusy, setSignOutBusy] = useState(false);

  const abortRef = useRef<AbortController | null>(null);
  const reqIdRef = useRef(0);

  const load = useCallback(
    async (quiet = false, nextLimit = limit) => {
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      const reqId = ++reqIdRef.current;

      if (quiet) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const res = await api.getMyBinDevices(
          { limit: nextLimit, offset: 0 },
          { signal: controller.signal },
        );
        if (controller.signal.aborted || reqId !== reqIdRef.current) return;
        setData(res);
      } catch (err) {
        if (controller.signal.aborted || isAbortError(err) || reqId !== reqIdRef.current) {
          return;
        }
        setError(getErrorMessage(err, "Failed to load your devices."));
      } finally {
        if (reqId === reqIdRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [limit],
  );

  // Profile-keyed reset so switching profiles NEVER flashes prior profile's sessions!
  useEffect(() => {
    abortRef.current?.abort();
    setData(null);
    setError(null);
    setSignOutConfirm(null);
    setLimit(25);
    void load(false, 25);
    return () => {
      reqIdRef.current += 1;
      abortRef.current?.abort();
    };
  }, [profileKey, load]);

  async function handleStopPlayback(item: MemberActivePlaybackItem) {
    setStoppingSessionId(item.session_id);
    try {
      const res = await api.stopMyPlaybackSession(item.session_id);
      if (res.already_ended) {
        toast.info(res.message || "That video had already stopped.");
      } else {
        toast.success(res.message || `Stopped "${item.title}".`);
      }
      await load(true);
      onStatusChanged?.();
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not stop playback. Please try again."));
    } finally {
      setStoppingSessionId(null);
    }
  }

  async function handleConfirmSignOut() {
    if (!signOutConfirm) return;
    setSignOutBusy(true);
    try {
      const res =
        signOutConfirm.mode === "others"
          ? await api.signOutMyDevice({ all_other_devices: true })
          : await api.signOutMyDevice({ login_session_id: signOutConfirm.session.id });
      if (res.already_signed_out) {
        toast.info(res.message || "That device was already signed out.");
      } else {
        toast.success(res.message || "Signed out device.");
      }
      setSignOutConfirm(null);
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not sign out device. Please try again."));
    } finally {
      setSignOutBusy(false);
    }
  }

  async function handleForgetNickname(dev: MemberKnownDeviceItem) {
    setForgettingKey(dev.device_key);
    try {
      const res = await api.forgetMyDeviceNickname(dev.device_key);
      toast.success(
        res.message || "Display name forgotten. This does not sign the device out of Silo.",
      );
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not forget display name."));
    } finally {
      setForgettingKey(null);
    }
  }

  if (loading && !data) {
    return <LoadingView label="Loading your devices..." />;
  }

  if (!data) {
    return (
      <ErrorBanner
        message={error || "Could not load your devices right now."}
        onRetry={() => void load(false)}
      />
    );
  }

  const activePlayback = data.active_playback ?? [];
  const loginSessions = data.login_sessions ?? [];
  const knownDevices = data.known_devices ?? [];
  const otherLoginCount = loginSessions.filter((s) => !s.is_current).length;

  return (
    <div className="space-y-6">
      {error && <ErrorBanner message={error} onRetry={() => void load(true)} />}

      {/* 1. Active Playback */}
      {canSessionsSummary && (
        <Card>
          <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex items-center gap-2 text-base">
              <Play className="text-primary h-4 w-4" />
              Active Playback
              <Badge variant={activePlayback.length > 0 ? "success" : "secondary"} className="tabular-nums">
                {activePlayback.length}
              </Badge>
            </CardTitle>
            <CardDescription>
              {data.is_primary_profile
                ? "Videos currently playing on your account. Stopping a video frees up a screen without signing out the device."
                : `Videos currently playing on ${data.profile_name || "your profile"}. You can stop your own stale streams anytime.`}
            </CardDescription>
          </div>
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={refreshing}
            onClick={() => void load(true)}
          >
            <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} />
            Refresh
          </Button>
        </CardHeader>
        <CardContent>
          {activePlayback.length === 0 ? (
            <EmptyPanel
              icon={Tv}
              title="Nothing playing right now"
              description="Active videos on your profile will appear here so you can stop a stale stream if needed."
            />
          ) : (
            <div className="space-y-2.5">
              {activePlayback.map((item) => {
                const DevIcon = deviceCategoryIcon(item.device_category);
                const isPaused = item.state === "paused";
                return (
                  <div
                    key={item.session_id || `${item.device_key}-${item.title}`}
                    className="border-border bg-surface/50 flex flex-col gap-3 rounded-xl border p-3.5 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <div className="flex min-w-0 items-start gap-3">
                      <div className="border-border bg-background/80 text-primary mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border">
                        <DevIcon className="h-4 w-4" />
                      </div>
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate text-sm font-semibold">{item.title}</span>
                          <Badge variant={isPaused ? "warning" : "success"} className="text-[0.65rem]">
                            {isPaused ? (
                              <>
                                <Pause className="h-2.5 w-2.5" />
                                Paused
                              </>
                            ) : (
                              <>
                                <Play className="h-2.5 w-2.5" />
                                Playing
                              </>
                            )}
                          </Badge>
                        </div>
                        <div className="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs">
                          <span className="text-foreground/90 font-medium">{item.device_name}</span>
                          {item.profile_name && (
                            <>
                              <span>·</span>
                              <span>Profile: {item.profile_name}</span>
                            </>
                          )}
                          {item.started_at && (
                            <>
                              <span>·</span>
                              <span title={formatDateTime(item.started_at)}>
                                Started {formatRelativeTime(item.started_at)}
                              </span>
                            </>
                          )}
                        </div>
                      </div>
                    </div>

                    {canSessionsControl && item.can_stop && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        className="text-destructive hover:text-destructive shrink-0"
                        disabled={stoppingSessionId === item.session_id}
                        onClick={() => void handleStopPlayback(item)}
                      >
                        {stoppingSessionId === item.session_id ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Square className="h-3.5 w-3.5" />
                        )}
                        Stop this video
                      </Button>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
        </Card>
      )}

      {/* 2. Signed-In Devices (Primary profile only; explained calmly for secondary/child profiles) */}
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex items-center gap-2 text-base">
              <ShieldCheck className="text-primary h-4 w-4" />
              Signed-In Devices
              {data.capabilities.is_primary_profile && (
                <Badge variant="secondary" className="tabular-nums">
                  {data.login_page.total}
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              Devices currently authenticated to your Silo account. Signing a device out revokes its
              login immediately.
            </CardDescription>
          </div>
          {data.capabilities.can_sign_out_devices && otherLoginCount > 0 && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="text-destructive hover:text-destructive shrink-0"
              onClick={() => setSignOutConfirm({ mode: "others", count: otherLoginCount })}
            >
              <LogOut className="h-3.5 w-3.5" />
              Sign out other devices ({otherLoginCount})
            </Button>
          )}
        </CardHeader>
        <CardContent>
          {!data.capabilities.is_primary_profile ? (
            <div className="border-border bg-surface/40 text-muted-foreground flex items-start gap-2.5 rounded-xl border p-3.5 text-xs">
              <Info className="text-info-label mt-0.5 h-4 w-4 shrink-0" />
              <div>
                <p className="text-foreground font-medium">Managed by the primary profile</p>
                <p className="mt-0.5">
                  {data.capabilities.sign_out_unavailable_reason ||
                    "Only the primary account profile can view or sign out signed-in devices."}
                </p>
              </div>
            </div>
          ) : !data.capabilities.can_sign_out_devices ? (
            <div className="border-warning/30 bg-warning/8 text-muted-foreground flex items-start gap-2.5 rounded-xl border p-3.5 text-xs">
              <AlertTriangle className="text-warning-label mt-0.5 h-4 w-4 shrink-0" />
              <div>
                <p className="text-foreground font-medium">Sign-out unavailable</p>
                <p className="mt-0.5">
                  {data.capabilities.sign_out_unavailable_reason ||
                    "Signing out devices isn't supported right now. Forgetting a local display name below does not sign out a device."}
                </p>
              </div>
            </div>
          ) : loginSessions.length === 0 ? (
            <EmptyPanel
              icon={MonitorSmartphone}
              title="No active device logins found"
              description="Signed-in Silo apps and browsers on your account will appear here."
            />
          ) : (
            <div className="space-y-2.5">
              {loginSessions.map((sess) => (
                <div
                  key={sess.id}
                  className="border-border bg-surface/50 flex flex-col gap-3 rounded-xl border p-3.5 sm:flex-row sm:items-center sm:justify-between"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate text-sm font-semibold">{sess.device_name}</span>
                      {sess.is_current && (
                        <Badge variant="success" className="text-[0.65rem]">
                          This device
                        </Badge>
                      )}
                      {sess.device_platform && (
                        <Badge variant="outline" className="text-[0.65rem]">
                          {sess.device_platform}
                        </Badge>
                      )}
                    </div>
                    <div className="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs tabular-nums">
                      {sess.last_seen_at && (
                        <span title={formatDateTime(sess.last_seen_at)}>
                          Last active {formatRelativeTime(sess.last_seen_at)}
                        </span>
                      )}
                      {sess.created_at && (
                        <>
                          <span>·</span>
                          <span title={formatDateTime(sess.created_at)}>
                            Signed in {formatRelativeTime(sess.created_at)}
                          </span>
                        </>
                      )}
                    </div>
                  </div>

                  {sess.can_sign_out && (
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      className="text-destructive hover:text-destructive shrink-0"
                      onClick={() => setSignOutConfirm({ mode: "single", session: sess })}
                    >
                      <LogOut className="h-3.5 w-3.5" />
                      Sign out this device
                    </Button>
                  )}
                </div>
              ))}

              {data.login_page.has_more && (
                <div className="pt-2 text-center">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      const next = limit + 25;
                      setLimit(next);
                      void load(true, next);
                    }}
                  >
                    Show more devices
                  </Button>
                </div>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      {/* 3. Saved Device Names (explicitly separated from login sessions!) */}
      {data.capabilities.is_primary_profile && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <Tag className="text-primary h-4 w-4" />
              Saved Device Names
              <Badge variant="secondary" className="tabular-nums">
                {data.devices_page.total}
              </Badge>
            </CardTitle>
            <CardDescription>
              Friendly labels saved for recognizing your screens. Forgetting a display name only
              clears the label — it does <strong>not</strong> sign that device out of Silo.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {knownDevices.length === 0 ? (
              <EmptyPanel
                icon={Tag}
                title="No saved device names yet"
                description="Devices you watch from will appear here with their friendly display labels."
              />
            ) : (
              <div className="space-y-2.5">
                {knownDevices.map((dev) => {
                  const DevIcon = deviceCategoryIcon(dev.category);
                  return (
                    <div
                      key={dev.device_key}
                      className="border-border bg-surface/40 flex flex-col gap-2.5 rounded-xl border p-3 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <div className="flex min-w-0 items-center gap-3">
                        <div className="border-border bg-background/80 text-muted-foreground flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border">
                          <DevIcon className="h-4 w-4" />
                        </div>
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="truncate text-sm font-medium">{dev.display_name}</span>
                            <Badge variant="outline" className="text-[0.65rem]">
                              {dev.category_label}
                            </Badge>
                          </div>
                          <div className="text-muted-foreground text-xs">
                            {dev.nickname ? `Default name: ${dev.raw_name}` : "Using default device name"}
                            {dev.last_seen_at ? ` · Seen ${formatRelativeTime(dev.last_seen_at)}` : ""}
                          </div>
                        </div>
                      </div>

                      {dev.can_forget_nickname && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          disabled={forgettingKey === dev.device_key}
                          onClick={() => void handleForgetNickname(dev)}
                          className="text-muted-foreground hover:text-foreground shrink-0"
                        >
                          {forgettingKey === dev.device_key ? "Forgetting..." : "Forget display name"}
                        </Button>
                      )}
                    </div>
                  );
                })}
                {data.devices_page.has_more && (
                  <div className="pt-2 text-center">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        const next = limit + 25;
                        setLimit(next);
                        void load(true, next);
                      }}
                    >
                      Show more saved devices
                    </Button>
                  </div>
                )}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {/* Confirmation Dialog for Sign Out (never closes on outside click or Escape) */}
      <Dialog
        open={signOutConfirm !== null}
        onOpenChange={(open) => {
          if (!open && !signOutBusy) setSignOutConfirm(null);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <LogOut className="text-destructive h-4 w-4" />
              {signOutConfirm?.mode === "others"
                ? `Sign out ${signOutConfirm.count} other device${signOutConfirm.count === 1 ? "" : "s"}?`
                : `Sign out "${signOutConfirm?.session.device_name}"?`}
            </DialogTitle>
            <DialogDescription>
              {signOutConfirm?.mode === "others"
                ? "This immediately revokes login access on all your other signed-in devices. This device will stay signed in."
                : signOutConfirm?.session.is_current
                  ? "This is the device you are currently using. Signing it out will end your current session and require signing in again."
                  : "This immediately revokes login access on that device. You will need to sign in again there to watch."}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2">
            <Button
              type="button"
              variant="outline"
              disabled={signOutBusy}
              onClick={() => setSignOutConfirm(null)}
            >
              Cancel
            </Button>
            <Button
              type="button"
              variant="destructive"
              disabled={signOutBusy}
              onClick={() => void handleConfirmSignOut()}
            >
              {signOutBusy ? "Signing out..." : "Confirm Sign Out"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
