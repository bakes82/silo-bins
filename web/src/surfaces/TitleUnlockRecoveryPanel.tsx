import { useState } from "react";
import { api, getErrorMessage } from "@/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { useServerCapabilities } from "@/lib/capabilities";
import { formatDateTime } from "@/lib/format";
import type { TitleUnlockRecovery } from "@/types";

export function TitleUnlockRecoveryPanel({
  recovery,
  onRefresh,
}: {
  recovery?: TitleUnlockRecovery;
  onRefresh: () => Promise<void> | void;
}) {
  const { hasCap } = useServerCapabilities();
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const canCleanUp = hasCap("profiles");
  if (!recovery || !recovery.items?.length) return null;
  async function retry(passId: string) {
    setBusy(passId);
    setError(null);
    try {
      const result = await api.retryTitleUnlockCleanup(passId);
      if (result.revert_error) setError(result.revert_error);
      await onRefresh();
    } catch (err) {
      setError(
        getErrorMessage(
          err,
          "Cleanup did not complete. Restore profile permission and retry.",
        ),
      );
    } finally {
      setBusy(null);
    }
  }
  return (
    <Card
      className={
        recovery.pending_count > 0 || !canCleanUp ? "border-warning/50" : ""
      }
    >
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          Title unlock cleanup
          <Badge variant={recovery.pending_count ? "warning" : "outline"}>
            {recovery.pending_count} pending
          </Badge>
        </CardTitle>
        <CardDescription>
          {recovery.active_count} active title unlocks still need profile access
          for removal. Before revoking <code>admin:users:profiles</code>, end
          these passes and verify cleanup. Revocation does not remove an
          allowance already applied in Silo.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-3">
        {recovery.pending_count > 0 && (
          <p role="status" className="text-warning-label text-sm">
            Expired or revoked title unlocks below may still allow playback.
            Their cleanup has not completed.
          </p>
        )}
        {!canCleanUp && (
          <p role="status" className="text-warning-label text-sm">
            Profile permission is missing. A server administrator must restore
            it in Silo Plugins, then retry cleanup here. Cleanup uses the
            current approved permissions.
          </p>
        )}
        <Button size="sm" variant="outline" asChild>
          <a href="/admin/plugins" target="_top">
            Review Silo plugin permissions
          </a>
        </Button>
        {error && (
          <p role="alert" className="text-destructive-label text-sm">
            {error}
          </p>
        )}
        <ul className="divide-border divide-y rounded-xl border">
          {recovery.items.map((item) => (
            <li
              key={item.pass_id}
              className="flex flex-wrap items-center justify-between gap-3 p-3 text-sm"
            >
              <div className="min-w-0 space-y-1">
                <p className="font-medium [overflow-wrap:anywhere]">
                  {item.title_name} · {item.profile_name || item.username}
                </p>
                <p className="text-muted-foreground text-xs">
                  {item.pending_cleanup ? "Cleanup pending" : "Active unlock"} ·
                  Expires {formatDateTime(item.expires_at)}
                </p>
              </div>
              {item.pending_cleanup && (
                <Button
                  size="sm"
                  disabled={!canCleanUp || busy !== null}
                  onClick={() => void retry(item.pass_id)}
                >
                  {busy === item.pass_id ? "Retrying…" : "Retry cleanup"}
                </Button>
              )}
            </li>
          ))}
        </ul>
        <p className="text-muted-foreground text-xs">
          For an active pass, open its Bin’s Gate Passes and revoke it before
          withdrawing profile access. If you remove an allowance directly in
          Silo, retry here to reconcile the record.
        </p>
      </CardContent>
    </Card>
  );
}
