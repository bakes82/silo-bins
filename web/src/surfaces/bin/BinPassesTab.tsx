import {
  AlertTriangle,
  ChevronDown,
  ChevronUp,
  Clock,
  History,
  Info,
  Loader2,
  Plus,
  RefreshCw,
  RotateCcw,
  Sparkles,
  Timer,
  Unlock,
  UserCheck,
  Zap,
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, formatRelativeTime } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { TimedPassDialog } from "@/surfaces/bin/TimedPassDialog";
import type { BinOverview, TimedPassView } from "@/types";

interface BinPassesTabProps {
  overview: BinOverview;
  onRefreshOverview: () => Promise<void> | void;
}

function formatCountdown(expiresAt: string, fallbackSeconds: number, nowMs: number): string {
  const parsed = new Date(expiresAt).getTime();
  const remSec = Number.isNaN(parsed)
    ? Math.max(0, Math.round(fallbackSeconds))
    : Math.max(0, Math.round((parsed - nowMs) / 1000));

  if (remSec <= 0) return "Expiring now";
  const totalMins = Math.max(1, Math.ceil(remSec / 60));
  const days = Math.floor(totalMins / (60 * 24));
  const hrs = Math.floor((totalMins % (60 * 24)) / 60);
  const mins = totalMins % 60;
  if (days > 0) {
    return hrs > 0 ? `Expires in ${days}d ${hrs}h` : `Expires in ${days}d`;
  }
  if (hrs > 0) {
    return mins > 0 ? `Expires in ${hrs}h ${mins}m` : `Expires in ${hrs}h`;
  }
  return `Expires in ${mins}m`;
}

function remainingSecondsNow(pass: TimedPassView, nowMs: number): number {
  const parsed = new Date(pass.expires_at).getTime();
  if (Number.isNaN(parsed)) return Math.max(0, pass.remaining_seconds);
  return Math.max(0, Math.round((parsed - nowMs) / 1000));
}

function resolvePassEffectiveState(pass: TimedPassView): string {
  if (pass.effective_state) return pass.effective_state;
  if (pass.detached) return "detached";
  if (pass.revert_error) return "revert_failed";
  return pass.status;
}

function passStateBadgeMeta(pass: TimedPassView): {
  variant: "success" | "warning" | "dangerSoft" | "info" | "secondary" | "outline";
  label: string;
} {
  const st = resolvePassEffectiveState(pass);
  switch (st) {
    case "applying":
      return { variant: "info", label: pass.state_label || "Applying" };
    case "active":
      return { variant: "success", label: pass.state_label || "Active" };
    case "revert_failed":
      return {
        variant: "dangerSoft",
        label: pass.state_label || "Needs Attention · Rollback Pending",
      };
    case "detached":
      return { variant: "outline", label: pass.state_label || "Detached" };
    case "failed":
      return { variant: "dangerSoft", label: pass.state_label || "Failed" };
    case "revoked":
      return {
        variant: pass.has_superseded_edits ? "warning" : "secondary",
        label:
          pass.state_label ||
          (pass.has_superseded_edits
            ? "Revoked (some fields kept permanent edits)"
            : "Revoked & reverted"),
      };
    case "expired":
    default:
      return {
        variant: pass.has_superseded_edits ? "warning" : "secondary",
        label:
          pass.state_label ||
          (pass.has_superseded_edits
            ? "Expired (some fields kept permanent edits)"
            : "Expired & reverted"),
      };
  }
}

export function BinPassesTab({ overview, onRefreshOverview }: BinPassesTabProps) {
  const { terms } = useTerms();
  const { bin } = overview;
  const readOnly = overview.read_only_profile;

  const [passes, setPasses] = useState<TimedPassView[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());

  const [dialogOpen, setDialogOpen] = useState(false);
  const [revokingPass, setRevokingPass] = useState<TimedPassView | null>(null);
  const [revokeBusy, setRevokeBusy] = useState(false);
  const [retryingPassId, setRetryingPassId] = useState<string | null>(null);
  const [historyOpen, setHistoryOpen] = useState(false);
  const requestIdRef = useRef(0);

  const load = useCallback(
    async (quiet = false) => {
      const reqId = ++requestIdRef.current;
      if (quiet) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const items = await api.listBinTimedPasses(bin.id);
        if (reqId !== requestIdRef.current) return;
        setPasses(items);
        setNowMs(Date.now());
      } catch (err) {
        if (reqId !== requestIdRef.current) return;
        setError(getErrorMessage(err, "Failed to load timed passes."));
      } finally {
        if (reqId === requestIdRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [bin.id],
  );

  useEffect(() => {
    setPasses([]);
    setError(null);
    void load(false);
    return () => {
      requestIdRef.current += 1;
    };
  }, [load]);

  // Keep live countdown labels fresh every 30s while tab is visible
  useEffect(() => {
    const tick = () => {
      if (document.visibilityState === "visible") {
        setNowMs(Date.now());
      }
    };
    const id = window.setInterval(tick, 30_000);
    document.addEventListener("visibilitychange", tick);
    return () => {
      window.clearInterval(id);
      document.removeEventListener("visibilitychange", tick);
    };
  }, []);

  const needsAttentionPasses = useMemo(
    () => passes.filter((p) => resolvePassEffectiveState(p) === "revert_failed"),
    [passes],
  );

  const activePasses = useMemo(
    () =>
      passes
        .filter((p) => {
          const st = resolvePassEffectiveState(p);
          return st === "active" || st === "applying";
        })
        .sort((a, b) => new Date(a.expires_at).getTime() - new Date(b.expires_at).getTime()),
    [passes],
  );

  const historyPasses = useMemo(
    () =>
      passes
        .filter((p) => {
          const st = resolvePassEffectiveState(p);
          return st !== "active" && st !== "applying" && st !== "revert_failed";
        })
        .sort(
          (a, b) =>
            new Date(b.reverted_at || b.expires_at).getTime() -
            new Date(a.reverted_at || a.expires_at).getTime(),
        ),
    [passes],
  );

  // Clearly separated Guest Account Expirations so families never confuse
  // guest-account expiry with a temporary title or policy pass!
  const expiringGuests = useMemo(
    () =>
      (overview.members ?? [])
        .filter((m) => Boolean(m.expires_at))
        .sort(
          (a, b) =>
            new Date(a.expires_at || 0).getTime() - new Date(b.expires_at || 0).getTime(),
        ),
    [overview.members],
  );

  const kpis = useMemo(() => {
    let titleUnlocks = 0;
    let policyBoosts = 0;
    let expiringSoon = 0;
    for (const p of activePasses) {
      if (p.kind === "title_unlock") titleUnlocks++;
      else policyBoosts++;
      const rem = remainingSecondsNow(p, nowMs);
      if (rem > 0 && rem < 24 * 3600) expiringSoon++;
    }
    return {
      totalActive: activePasses.length,
      titleUnlocks,
      policyBoosts,
      expiringSoon,
      needsAttention: needsAttentionPasses.length,
    };
  }, [activePasses, needsAttentionPasses.length, nowMs]);

  async function handleRetryRevert(pass: TimedPassView) {
    setRetryingPassId(pass.id);
    try {
      const updated = await api.retryTimedPassRevert(bin.id, pass.id);
      if (resolvePassEffectiveState(updated) === "revert_failed") {
        toast.error(
          updated.revert_error || "Rollback still failed. Check Silo connectivity and try again.",
        );
      } else {
        toast.success(`Completed rollback for "${pass.label}" (${pass.username}).`);
      }
      await Promise.all([load(true), onRefreshOverview()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to retry rollback."));
    } finally {
      setRetryingPassId(null);
    }
  }

  async function handleConfirmRevoke() {
    if (!revokingPass) return;
    setRevokeBusy(true);
    try {
      await api.revokeBinTimedPass(bin.id, revokingPass.id);
      toast.success(`Revoked "${revokingPass.label}" and reverted changes for ${revokingPass.username}.`);
      setRevokingPass(null);
      await Promise.all([load(true), onRefreshOverview()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to revoke timed pass."));
    } finally {
      setRevokeBusy(false);
    }
  }

  if (loading && passes.length === 0 && !error) {
    return <LoadingView label={`Loading ${terms.pass_plural.toLowerCase()}...`} />;
  }

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{bin.name}</Badge>
            <Badge variant="outline" className="tabular-nums">
              {kpis.totalActive} active{" "}
              {kpis.totalActive === 1 ? terms.pass_singular : terms.pass_plural}
            </Badge>
          </div>
        }
        title={terms.pass_plural}
        subtitle={`Grant temporary title unlocks or time-limited library, download, stream, and ${terms.subgroup_singular} boosts that automatically revert on expiration.`}
        actions={
          <>
            <Button variant="outline" onClick={() => void load(true)} disabled={refreshing}>
              <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
              Refresh
            </Button>
            {!readOnly && (
              <Button onClick={() => setDialogOpen(true)}>
                <Plus className="h-4 w-4" />
                Grant {terms.pass_singular}
              </Button>
            )}
          </>
        }
      />

      {error && <ErrorBanner message={error} onRetry={() => void load(false)} />}

      {/* Rollback Pending / Needs Attention Banner (NEVER claims access is removed!) */}
      {needsAttentionPasses.length > 0 && (
        <Card className="border-destructive/40 bg-destructive/5">
          <CardHeader className="pb-3">
            <CardTitle className="text-destructive-label flex items-center gap-2 text-base">
              <AlertTriangle className="h-4 w-4 shrink-0" />
              Needs Attention · Rollback Pending
              <Badge variant="dangerSoft" className="tabular-nums">
                {needsAttentionPasses.length}
              </Badge>
            </CardTitle>
            <CardDescription>
              Temporary access has ended, but automatic rollback has not completed yet. Retry
              rollback safely below — existing permanent edits will be preserved.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            {needsAttentionPasses.map((pass) => (
              <div
                key={pass.id}
                className="border-destructive/30 bg-background/85 flex flex-col gap-3 rounded-xl border p-3.5 lg:flex-row lg:items-center lg:justify-between"
              >
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="dangerSoft">Needs Attention · Rollback Pending</Badge>
                    <span className="text-sm font-semibold">{pass.label}</span>
                    <Badge variant="outline" className="text-[0.68rem]">
                      {pass.target_scope_label || pass.username}
                    </Badge>
                  </div>
                  <p className="text-muted-foreground text-xs">{pass.summary}</p>
                  {pass.revert_error && (
                    <p className="text-destructive text-xs">Last rollback error: {pass.revert_error}</p>
                  )}
                </div>
                {!readOnly && pass.can_retry_revert !== false && (
                  <Button
                    type="button"
                    size="sm"
                    variant="destructive"
                    disabled={retryingPassId === pass.id}
                    onClick={() => void handleRetryRevert(pass)}
                  >
                    {retryingPassId === pass.id ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <RotateCcw className="h-3.5 w-3.5" />
                    )}
                    Retry Rollback
                  </Button>
                )}
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      {/* KPI Strip */}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <KpiCard
          label="Active Passes"
          value={kpis.totalActive}
          icon={Timer}
          subtext="Currently live temporary unlocks & boosts"
        />
        <KpiCard
          label="Title Unlocks"
          value={kpis.titleUnlocks}
          icon={Unlock}
          subtext="Temporary content rating exceptions"
        />
        <KpiCard
          label="Policy Boosts"
          value={kpis.policyBoosts}
          icon={Zap}
          subtext="Temporary libraries, downloads, streams & tiers"
        />
        <KpiCard
          label="Expiring Soon (<24h)"
          value={kpis.expiringSoon}
          icon={Clock}
          subtext="Will auto-revert within the next 24 hours"
        />
      </div>

      {/* Active Passes Card */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Sparkles className="text-primary h-4 w-4" />
            Active Passes
            {activePasses.length > 0 && (
              <Badge variant="default" className="tabular-nums">
                {activePasses.length}
              </Badge>
            )}
          </CardTitle>
          <CardDescription>
            Each pass automatically restores the member&apos;s previous permissions and profile
            rules when the timer runs out.
          </CardDescription>
        </CardHeader>
        <CardContent>
          {activePasses.length === 0 ? (
            <EmptyPanel
              icon={Timer}
              title="No active timed passes"
              description="Grant a temporary policy boost (like offline downloads for travel or a weekend 4K bump) or unlock a specific title for a restricted profile."
              action={
                !readOnly ? (
                  <Button size="sm" onClick={() => setDialogOpen(true)}>
                    <Plus className="h-4 w-4" />
                    Grant Timed Pass
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <div className="space-y-3">
              {activePasses.map((pass) => {
                const remSec = remainingSecondsNow(pass, nowMs);
                const expiringSoon = remSec < 24 * 3600;
                const isUnlock = pass.kind === "title_unlock";
                return (
                  <div
                    key={pass.id}
                    className="border-border bg-surface/60 flex flex-col gap-3 rounded-xl border p-4 lg:flex-row lg:items-center lg:justify-between"
                  >
                    <div className="min-w-0 space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <Badge variant={isUnlock ? "info" : "warning"}>
                          {isUnlock ? (
                            <>
                              <Unlock className="h-3 w-3" />
                              Title Unlock
                            </>
                          ) : (
                            <>
                              <Zap className="h-3 w-3" />
                              Policy Boost
                            </>
                          )}
                        </Badge>
                        <span className="text-sm font-semibold">{pass.label}</span>
                        {isUnlock && pass.title_rating && (
                          <Badge variant="outline" className="text-[0.68rem]">
                            {pass.title_rating}
                          </Badge>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
                        <span className="font-medium text-foreground">
                          {pass.target_display_name || pass.username}
                        </span>
                        <Badge variant="secondary" className="px-1.5 py-0 text-[0.68rem]">
                          {pass.target_scope_label ||
                            (pass.profile_name
                              ? `${pass.profile_name}'s profile only`
                              : `${pass.username}'s whole account`)}
                        </Badge>
                        {resolvePassEffectiveState(pass) === "applying" && (
                          <Badge variant="info" className="px-1.5 py-0 text-[0.68rem]">
                            Applying
                          </Badge>
                        )}
                        <span className="text-muted-foreground">·</span>
                        <span className="text-muted-foreground">{pass.summary}</span>
                      </div>

                      {pass.reason && (
                        <p className="text-muted-foreground text-xs italic">
                          &ldquo;{pass.reason}&rdquo;
                        </p>
                      )}

                      <div className="text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-[0.7rem] tabular-nums">
                        <span>
                          Granted by{" "}
                          <strong className="text-foreground/90">{pass.created_by_name}</strong>{" "}
                          {formatRelativeTime(pass.created_at)}
                        </span>
                        <span title={formatDateTime(pass.expires_at)}>
                          Ends {formatDateTime(pass.expires_at)}
                        </span>
                      </div>
                    </div>

                    <div className="flex shrink-0 flex-wrap items-center gap-2.5">
                      <Badge
                        variant={expiringSoon ? "warning" : "success"}
                        className="tabular-nums"
                        title={formatDateTime(pass.expires_at)}
                      >
                        <Clock className="h-3 w-3" />
                        {formatCountdown(pass.expires_at, pass.remaining_seconds, nowMs)}
                      </Badge>

                      {!readOnly && (
                        <Button
                          size="sm"
                          variant="outline"
                          className="text-destructive hover:text-destructive"
                          onClick={() => setRevokingPass(pass)}
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          Revoke &amp; Revert
                        </Button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Collapsible Recent History */}
      {historyPasses.length > 0 && (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2">
                <History className="text-muted-foreground h-4 w-4" />
                Recent History (Expired &amp; Revoked)
                <Badge variant="secondary" className="tabular-nums">
                  {historyPasses.length}
                </Badge>
              </CardTitle>
              <CardDescription>
                Completed and manually revoked passes with automatic revert status.
              </CardDescription>
            </div>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => setHistoryOpen((prev) => !prev)}
            >
              {historyOpen ? "Hide" : "Show"}
              {historyOpen ? (
                <ChevronUp className="h-4 w-4" />
              ) : (
                <ChevronDown className="h-4 w-4" />
              )}
            </Button>
          </CardHeader>
          {historyOpen && (
            <CardContent>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>Pass</TableHead>
                    <TableHead>Member</TableHead>
                    <TableHead>Summary</TableHead>
                    <TableHead>Status</TableHead>
                    <TableHead>Ended</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {historyPasses.map((pass) => (
                    <TableRow key={pass.id}>
                      <TableCell>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge variant="outline" className="text-[0.65rem]">
                            {pass.kind === "title_unlock" ? "Title Unlock" : "Policy Boost"}
                          </Badge>
                          <span className="text-xs font-semibold">{pass.label}</span>
                        </div>
                        {pass.reason && (
                          <div className="text-muted-foreground mt-0.5 text-[0.7rem] italic">
                            {pass.reason}
                          </div>
                        )}
                      </TableCell>
                      <TableCell className="text-xs">
                        <div className="font-medium">{pass.username}</div>
                        {pass.profile_name && (
                          <div className="text-muted-foreground text-[0.7rem]">
                            {pass.profile_name}
                          </div>
                        )}
                      </TableCell>
                      <TableCell className="text-muted-foreground max-w-xs text-xs">
                        {pass.summary}
                      </TableCell>
                      <TableCell>
                        {(() => {
                          const meta = passStateBadgeMeta(pass);
                          return (
                            <div className="flex flex-col gap-1">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <Badge variant={meta.variant} className="text-[0.68rem]">
                                  {meta.label}
                                </Badge>
                                {pass.revert_error && (
                                  <Badge variant="dangerSoft" title={pass.revert_error}>
                                    <AlertTriangle className="h-3 w-3" />
                                    Rollback pending
                                  </Badge>
                                )}
                              </div>
                              {pass.has_superseded_edits && pass.superseded_summary && (
                                <span className="text-muted-foreground flex items-center gap-1 text-[0.68rem]">
                                  <Info className="h-3 w-3 shrink-0" />
                                  {pass.superseded_summary}
                                </span>
                              )}
                            </div>
                          );
                        })()}
                      </TableCell>
                      <TableCell
                        className="text-muted-foreground whitespace-nowrap text-xs tabular-nums"
                        title={formatDateTime(pass.reverted_at || pass.expires_at)}
                      >
                        {formatRelativeTime(pass.reverted_at || pass.expires_at)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </CardContent>
          )}
        </Card>
      )}

      {/* Clearly Separated Guest Account Expirations (HH-15) */}
      {expiringGuests.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-base">
              <UserCheck className="text-primary h-4 w-4" />
              Guest Account Expirations
              <Badge variant="secondary" className="tabular-nums">
                {expiringGuests.length}
              </Badge>
            </CardTitle>
            <CardDescription>
              Full guest accounts scheduled to automatically disable or delete — separate from
              individual title unlocks and capability passes above.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-2.5">
            {expiringGuests.map((guest) => (
              <div
                key={guest.id}
                className="border-border bg-surface/40 flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5 text-xs"
              >
                <div className="min-w-0 space-y-0.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-sm font-semibold">{guest.username}</span>
                    <Badge variant="outline" className="text-[0.65rem]">
                      Guest account ({guest.expiry_action === "delete" ? "auto-delete" : "auto-disable"})
                    </Badge>
                    {guest.sub_group_name && (
                      <span className="text-muted-foreground">· {guest.sub_group_name}</span>
                    )}
                  </div>
                  {guest.member_note && (
                    <p className="text-muted-foreground italic">&ldquo;{guest.member_note}&rdquo;</p>
                  )}
                </div>
                {guest.expires_at && (
                  <Badge
                    variant={guest.is_expired ? "dangerSoft" : "warning"}
                    className="tabular-nums"
                    title={formatDateTime(guest.expires_at)}
                  >
                    <Clock className="h-3 w-3" />
                    {guest.is_expired
                      ? `Expired ${formatDateTime(guest.expires_at)}`
                      : `Account expires ${formatDateTime(guest.expires_at)}`}
                  </Badge>
                )}
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      <TimedPassDialog
        open={dialogOpen}
        onOpenChange={setDialogOpen}
        overview={overview}
        onCreated={async () => {
          await Promise.all([load(true), onRefreshOverview()]);
        }}
      />

      <ConfirmActionDialog
        open={revokingPass !== null}
        onOpenChange={(open) => !open && setRevokingPass(null)}
        title={`Revoke "${revokingPass?.label ?? ""}"?`}
        description={`This immediately ends the timed pass for ${revokingPass?.username ?? "this member"} and reverts all temporary permissions, libraries, or title unlocks back to their prior state.`}
        confirmLabel="Revoke & Revert"
        busy={revokeBusy}
        onConfirm={handleConfirmRevoke}
      />
    </div>
  );
}
