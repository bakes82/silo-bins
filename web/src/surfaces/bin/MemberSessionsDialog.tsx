import { Loader2, LogOut, MonitorSmartphone, RefreshCw, Smartphone } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { ConfirmActionDialog, EmptyPanel, ErrorBanner } from "@/components/StateScreens";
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
import { formatDateTime, formatRelativeTime } from "@/lib/format";
import type { MemberLoginSession, MemberLoginSessionsView, BinMemberView } from "@/types";

interface MemberSessionsDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  member: BinMemberView | null;
  readOnly: boolean;
  canSignOutAll: boolean;
  onChanged?: () => Promise<void> | void;
}

export function MemberSessionsDialog({
  open,
  onOpenChange,
  binId,
  member,
  readOnly,
  canSignOutAll,
  onChanged,
}: MemberSessionsDialogProps) {
  const [data, setData] = useState<MemberLoginSessionsView | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [revokingId, setRevokingId] = useState<string | null>(null);
  const [confirmSignOutAll, setConfirmSignOutAll] = useState(false);
  const [signingOutAll, setSigningOutAll] = useState(false);
  const requestIdRef = useRef(0);
  const memberId = member?.id ?? null;

  const load = useCallback(async () => {
    if (!memberId) return;
    const reqId = ++requestIdRef.current;
    setLoading(true);
    setError(null);
    try {
      const res = await api.listMemberLoginSessions(binId, memberId);
      if (reqId !== requestIdRef.current) return;
      setData(res);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      setError(getErrorMessage(err, "Failed to load signed-in devices."));
    } finally {
      if (reqId === requestIdRef.current) {
        setLoading(false);
      }
    }
  }, [binId, memberId]);

  useEffect(() => {
    if (open && memberId) {
      setData(null);
      setError(null);
      void load();
    } else {
      requestIdRef.current += 1;
      setData(null);
      setError(null);
    }
    return () => {
      requestIdRef.current += 1;
    };
  }, [open, memberId, load]);

  async function handleRevokeOne(sess: MemberLoginSession) {
    if (!member) return;
    setRevokingId(sess.id);
    try {
      await api.revokeMemberLoginSession(binId, member.id, sess.id);
      toast.success(
        `Signed out "${sess.device_name || sess.device_platform || "device"}" for ${member.username}.`,
      );
      await Promise.all([load(), onChanged?.()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to sign out device."));
    } finally {
      setRevokingId(null);
    }
  }

  async function handleConfirmSignOutAll() {
    if (!member) return;
    setSigningOutAll(true);
    try {
      const res = await api.signOutMemberAllDevices(binId, member.id);
      toast.success(
        `Signed out ${member.username} everywhere (${res.login_sessions_revoked} login session${res.login_sessions_revoked === 1 ? "" : "s"} revoked${res.streams_stopped > 0 ? `, ${res.streams_stopped} active stream${res.streams_stopped === 1 ? "" : "s"} stopped` : ""}).`,
      );
      setConfirmSignOutAll(false);
      await Promise.all([load(), onChanged?.()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to sign out all devices."));
    } finally {
      setSigningOutAll(false);
    }
  }

  const sessions = data?.sessions ?? [];
  const activeStreams = data?.active_streams ?? 0;

  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <MonitorSmartphone className="text-muted-foreground h-5 w-5" />
              Devices &amp; Sessions — {member?.username}
            </DialogTitle>
            <DialogDescription>
              Inspect live signed-in devices for this member and sign out individual devices or all
              devices at once (useful if a password was shared or a hotel TV was left signed in).
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant="secondary" className="tabular-nums">
                  {sessions.length} signed-in device{sessions.length === 1 ? "" : "s"}
                </Badge>
                {activeStreams > 0 && (
                  <Badge variant="info" className="tabular-nums">
                    {activeStreams} active stream{activeStreams === 1 ? "" : "s"}
                  </Badge>
                )}
              </div>

              <div className="flex items-center gap-2">
                <Button size="sm" variant="outline" onClick={() => void load()} disabled={loading}>
                  <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
                  Refresh
                </Button>
                {!readOnly && canSignOutAll && (sessions.length > 0 || activeStreams > 0) && (
                  <Button
                    size="sm"
                    variant="destructive"
                    onClick={() => setConfirmSignOutAll(true)}
                  >
                    <LogOut className="h-3.5 w-3.5" />
                    Sign Out All Devices
                  </Button>
                )}
              </div>
            </div>

            {error && <ErrorBanner message={error} onRetry={() => void load()} />}

            {loading && !data ? (
              <div className="text-muted-foreground flex items-center justify-center gap-2 py-10 text-sm">
                <Loader2 className="h-4 w-4 animate-spin" />
                Loading active sessions...
              </div>
            ) : sessions.length === 0 ? (
              <EmptyPanel
                icon={Smartphone}
                title="No active login sessions"
                description={`${member?.username ?? "This member"} is not currently signed in on any device.`}
              />
            ) : (
              <div className="border-border bg-card/40 max-h-80 divide-y divide-border/60 overflow-y-auto overlay-scroll rounded-lg border">
                {sessions.map((sess) => (
                  <div
                    key={sess.id}
                    className="flex flex-col gap-2 px-3.5 py-3 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-sm font-semibold">
                          {sess.device_name || "Signed-in Device"}
                        </span>
                        {sess.device_platform && (
                          <Badge variant="outline" className="text-[0.6875rem]">
                            {sess.device_platform}
                          </Badge>
                        )}
                      </div>
                      <div className="text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs tabular-nums">
                        {sess.ip_address && <span>IP: {sess.ip_address}</span>}
                        <span title={formatDateTime(sess.created_at)}>
                          Signed in {formatRelativeTime(sess.created_at)}
                        </span>
                        {sess.last_seen_at && (
                          <span title={formatDateTime(sess.last_seen_at)}>
                            Last active {formatRelativeTime(sess.last_seen_at)}
                          </span>
                        )}
                      </div>
                    </div>

                    {!readOnly && canSignOutAll && (
                      <Button
                        size="sm"
                        variant="outline"
                        className="text-destructive hover:text-destructive shrink-0"
                        disabled={revokingId === sess.id}
                        onClick={() => void handleRevokeOne(sess)}
                      >
                        <LogOut className="h-3.5 w-3.5" />
                        {revokingId === sess.id ? "Signing out..." : "Sign Out"}
                      </Button>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Close
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmActionDialog
        open={confirmSignOutAll}
        onOpenChange={setConfirmSignOutAll}
        title={`Sign out "${member?.username ?? ""}" from all devices?`}
        description={`This revokes all ${sessions.length} live login session${sessions.length === 1 ? "" : "s"}${activeStreams > 0 ? ` and stops ${activeStreams} active playback stream${activeStreams === 1 ? "" : "s"}` : ""}. Their password and profile data remain unchanged.`}
        confirmLabel="Sign Out All Devices"
        busy={signingOutAll}
        onConfirm={handleConfirmSignOutAll}
      />
    </>
  );
}
