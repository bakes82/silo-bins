import {
  AlertTriangle,
  Bell,
  BellOff,
  CheckCircle2,
  Clock,
  Coins,
  Film,
  Hourglass,
  Info,
  Loader2,
  MessageSquarePlus,
  Play,
  RefreshCw,
  Timer,
  Tv,
  Unlock,
  Users,
  X,
  XCircle,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage, isAbortError } from "@/api";
import { EmptyPanel, ErrorBanner } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  formatDateTime,
  formatExpiryRelative,
  formatMinutes,
  formatRelativeTime,
} from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  MemberAsk,
  MyBinRequestItem,
  MyBinRequestsView,
  MyBinStatusView,
  ScreenTimeBankTx,
} from "@/types";

interface MemberRequestsSectionProps {
  profileKey?: string;
  status: MyBinStatusView;
  cancellingAskId: string | null;
  redeemingBank: boolean;
  onCancelAsk: (ask: MemberAsk) => void;
  onAskExtraTime: () => void;
  onAskTitlePass: () => void;
  onRequestReward?: () => void;
  onOpenPlaybackHelp?: () => void;
  onQuickRedeemBank: () => void;
}

function askStatusMeta(status: MemberAsk["status"]) {
  switch (status) {
    case "approved":
      return { variant: "success" as const, icon: CheckCircle2, label: "Approved" };
    case "declined":
      return { variant: "dangerSoft" as const, icon: XCircle, label: "Declined" };
    case "pending":
    default:
      return { variant: "warning" as const, icon: Hourglass, label: "Pending" };
  }
}

function formatBankTxLabel(tx: ScreenTimeBankTx, timeBankLabel: string, rewardLabel: string): string {
  const note = tx.note?.trim();
  if (note) return note;
  switch (tx.kind) {
    case "redeem":
      return "Redeemed for viewing time";
    case "rollover":
      return "Unused daily rollover";
    case "deposit":
      return tx.actor_username ? `${rewardLabel} from ${tx.actor_username}` : `${rewardLabel} deposit`;
    case "deduct":
      return tx.actor_username ? `Adjusted by ${tx.actor_username}` : `${timeBankLabel} adjustment`;
    default:
      return `${timeBankLabel} update`;
  }
}

function safePlayableHref(raw: string | undefined): string | null {
  const trimmed = (raw ?? "").trim();
  if (!trimmed || !trimmed.startsWith("/") || trimmed.startsWith("//")) return null;
  return trimmed;
}

function progressBadgeMeta(stage: string) {
  switch (stage) {
    case "ready":
      return { variant: "success" as const, icon: CheckCircle2 };
    case "partially_available":
      return { variant: "info" as const, icon: Play };
    case "getting_title":
      return { variant: "info" as const, icon: Hourglass };
    case "waiting_family_approval":
    case "waiting_server_approval":
      return { variant: "warning" as const, icon: Clock };
    case "declined":
    case "failed":
      return { variant: "dangerSoft" as const, icon: XCircle };
    case "cancelled":
      return { variant: "secondary" as const, icon: XCircle };
    default:
      return { variant: "outline" as const, icon: AlertTriangle };
  }
}

function RequestProgressTimeline({
  item,
  groupSingular,
}: {
  item: MyBinRequestItem;
  groupSingular: string;
}) {
  const prog = item.progress;
  const step0Label =
    prog.stage === "waiting_server_approval"
      ? "Waiting for server approval"
      : `Waiting for ${groupSingular} approval`;
  const step2Label =
    prog.stage === "partially_available" ? "Some episodes ready" : "Ready to watch";
  const steps = [step0Label, "Getting the title", step2Label];

  if (prog.step_index < 0) {
    return null;
  }

  return (
    <div className="mt-2 grid grid-cols-3 gap-1.5" aria-label="Request progress timeline">
      {steps.map((label, idx) => {
        const done = idx < prog.step_index || (idx === prog.step_index && prog.playable);
        const current = idx === prog.step_index && !prog.playable;
        return (
          <div key={label} className="space-y-1">
            <div
              className={cn(
                "h-1.5 rounded-full transition-colors",
                done
                  ? "bg-emerald-500"
                  : current
                    ? "bg-primary"
                    : "bg-border/70",
              )}
            />
            <div
              className={cn(
                "truncate text-[0.65rem]",
                done || current ? "text-foreground font-medium" : "text-muted-foreground",
              )}
              title={label}
            >
              {label}
            </div>
          </div>
        );
      })}
    </div>
  );
}

export function MemberRequestsSection({
  profileKey,
  status,
  cancellingAskId,
  redeemingBank,
  onCancelAsk,
  onAskExtraTime,
  onAskTitlePass,
  onRequestReward,
  onQuickRedeemBank,
}: MemberRequestsSectionProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canMediaRequests = hasCap("requests_moderate");
  const canTitlePass = hasCap("catalog_read") && hasCap("profiles");
  const asks = status.my_asks ?? [];
  const receipts = status.my_receipts ?? [];
  const activePasses = status.active_passes ?? [];
  const timeBank = status.time_bank;
  const qa = status.quick_actions;
  const stepMins = qa.redeem_step_minutes || timeBank?.redeem_step_minutes || 15;

  // HH-05: Media request progress & follow state
  const [mediaReqs, setMediaReqs] = useState<MyBinRequestsView | null>(null);
  const [mediaLoading, setMediaLoading] = useState(true);
  const [mediaError, setMediaError] = useState<string | null>(null);
  const [followBusyKey, setFollowBusyKey] = useState<string | null>(null);
  const reqAbortRef = useRef<AbortController | null>(null);
  const reqIdRef = useRef(0);

  const loadMediaRequests = useCallback(async (quiet = false) => {
    reqAbortRef.current?.abort();
    const controller = new AbortController();
    reqAbortRef.current = controller;
    const id = ++reqIdRef.current;
    if (!quiet) setMediaLoading(true);
    setMediaError(null);
    try {
      const res = await api.getMyBinRequests({ signal: controller.signal });
      if (controller.signal.aborted || id !== reqIdRef.current) return;
      setMediaReqs(res);
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err) || id !== reqIdRef.current) return;
      setMediaError(getErrorMessage(err, "Could not load media request progress."));
    } finally {
      if (id === reqIdRef.current) setMediaLoading(false);
    }
  }, []);

  useEffect(() => {
    reqAbortRef.current?.abort();
    setMediaReqs(null);
    setMediaError(null);
    if (!canMediaRequests) {
      setMediaLoading(false);
      return;
    }
    void loadMediaRequests(false);
    return () => {
      reqIdRef.current += 1;
      reqAbortRef.current?.abort();
    };
  }, [profileKey, status.profile_id, canMediaRequests, loadMediaRequests]);

  async function handleToggleFollow(item: MyBinRequestItem) {
    const busyKey = item.request_id || item.canonical_media_key;
    setFollowBusyKey(busyKey);
    try {
      if (item.is_following && item.subscription_id) {
        await api.unfollowMyBinRequest(item.subscription_id);
        toast.success(`Unfollowed "${item.title}".`);
      } else {
        await api.followMyBinRequest({
          request_id: item.request_id,
          canonical_media_key: item.canonical_media_key,
          title: item.title,
          media_type: item.media_type,
          season_scope: item.season_scope,
        });
        toast.success(`Following "${item.title}". We'll notify you when it's ready to watch.`);
      }
      await loadMediaRequests(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not update follow status."));
    } finally {
      setFollowBusyKey(null);
    }
  }

  const myMediaItems = mediaReqs?.my_requests ?? [];
  const householdMediaItems = mediaReqs?.household_active ?? [];

  return (
    <div className="space-y-6">
      {/* HH-05: Media Requests Progress & Watch Readiness */}
      {canMediaRequests && (
        <Card>
          <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex items-center gap-2 text-base">
              <Film className="text-primary h-4 w-4" />
              Media Requests &amp; Watch Readiness
              {myMediaItems.length > 0 && (
                <Badge variant="secondary" className="tabular-nums">
                  {myMediaItems.length}
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              Track when your requested movies and shows are approved, being fetched, and ready to
              watch on your profile.
            </CardDescription>
          </div>
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={mediaLoading}
            onClick={() => void loadMediaRequests(false)}
          >
            <RefreshCw className={`h-3.5 w-3.5 ${mediaLoading ? "animate-spin" : ""}`} />
            Refresh
          </Button>
        </CardHeader>
        <CardContent className="space-y-4">
          {mediaError && (
            <ErrorBanner message={mediaError} onRetry={() => void loadMediaRequests(false)} />
          )}

          {mediaLoading && !mediaReqs ? (
            <div className="text-muted-foreground flex items-center gap-2 py-4 text-xs">
              <Loader2 className="h-4 w-4 animate-spin" />
              Checking request progress...
            </div>
          ) : myMediaItems.length === 0 ? (
            <EmptyPanel
              icon={Film}
              title="No media requests tracked yet"
              description={`Titles you request in Silo — or ${terms.group_singular} requests you follow below — will show live readiness progress here.`}
            />
          ) : (
            <div className="space-y-3">
              {myMediaItems.map((item) => {
                const meta = progressBadgeMeta(item.progress.stage);
                const StageIcon = meta.icon;
                const watchHref = item.progress.playable
                  ? safePlayableHref(item.playable_url || item.progress.playable_url)
                  : null;
                const busyKey = item.request_id || item.canonical_media_key;
                const MediaIcon = item.media_type === "series" ? Tv : Film;

                return (
                  <div
                    key={item.request_id || item.subscription_id || item.canonical_media_key}
                    className="border-border bg-surface/50 rounded-xl border p-3.5"
                  >
                    <div className="flex flex-col gap-2.5 sm:flex-row sm:items-start sm:justify-between">
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <MediaIcon className="text-muted-foreground h-3.5 w-3.5 shrink-0" />
                          <span className="text-sm font-semibold">
                            {item.title}
                            {item.year ? ` (${item.year})` : ""}
                          </span>
                          <Badge variant={meta.variant} className="text-[0.68rem]">
                            <StageIcon className="h-3 w-3" />
                            {item.progress.stage_label}
                          </Badge>
                          {item.season_scope && item.media_type === "series" && (
                            <Badge variant="outline" className="text-[0.65rem]">
                              {item.season_scope === "all" ? "All seasons" : item.season_scope}
                            </Badge>
                          )}
                          {item.is_household_shared && (
                            <Badge variant="secondary" className="text-[0.65rem]">
                              Followed
                            </Badge>
                          )}
                        </div>
                        <p className="text-muted-foreground text-xs">{item.progress.stage_detail}</p>
                        {item.progress.next_action && (
                          <p className="text-muted-foreground flex items-center gap-1.5 text-[0.72rem]">
                            <Info className="h-3 w-3 shrink-0" />
                            <span>{item.progress.next_action}</span>
                          </p>
                        )}
                      </div>

                      <div className="flex shrink-0 flex-wrap items-center gap-2">
                        {watchHref && (
                          <Button asChild size="sm">
                            <a href={watchHref}>
                              <Play className="h-3.5 w-3.5" />
                              Watch Now
                            </a>
                          </Button>
                        )}
                        {!item.progress.playable &&
                          item.progress.stage !== "declined" &&
                          item.progress.stage !== "cancelled" &&
                          item.progress.stage !== "failed" && (
                            <Button
                              type="button"
                              size="xs"
                              variant={item.is_following ? "secondary" : "outline"}
                              disabled={followBusyKey === busyKey}
                              onClick={() => void handleToggleFollow(item)}
                            >
                              {item.is_following ? (
                                <>
                                  <BellOff className="h-3 w-3" />
                                  Following
                                </>
                              ) : (
                                <>
                                  <Bell className="h-3 w-3" />
                                  Notify me
                                </>
                              )}
                            </Button>
                          )}
                      </div>
                    </div>

                    <RequestProgressTimeline item={item} groupSingular={terms.group_singular} />
                  </div>
                );
              })}
            </div>
          )}

          {/* Active Group Requests (anonymous — follow instead of duplicating!) */}
          {householdMediaItems.length > 0 && (
            <div className="border-border/70 border-t pt-4">
              <div className="mb-2.5 flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 text-xs font-semibold">
                  <Users className="text-primary h-3.5 w-3.5" />
                  <span>Active {terms.group_singular} Requests</span>
                </div>
                <span className="text-muted-foreground text-[0.7rem]">
                  Follow an existing request to get notified when it&apos;s ready
                </span>
              </div>
              <div className="space-y-2">
                {householdMediaItems.map((item) => {
                  const meta = progressBadgeMeta(item.progress.stage);
                  const busyKey = item.request_id || item.canonical_media_key;
                  const watchHref = item.progress.playable
                    ? safePlayableHref(item.playable_url || item.progress.playable_url)
                    : null;
                  return (
                    <div
                      key={item.request_id || item.canonical_media_key}
                      className="border-border/70 bg-surface/40 flex flex-col gap-2 rounded-xl border px-3.5 py-2.5 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <div className="min-w-0 space-y-0.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate text-sm font-medium">
                            {item.title}
                            {item.year ? ` (${item.year})` : ""}
                          </span>
                          <Badge variant={meta.variant} className="text-[0.65rem]">
                            {item.progress.stage_label}
                          </Badge>
                          {item.follower_count > 0 && (
                            <span className="text-muted-foreground text-[0.68rem] tabular-nums">
                              {item.follower_count} following
                            </span>
                          )}
                        </div>
                        <p className="text-muted-foreground text-[0.72rem]">
                          {terms.group_singular} request · {item.progress.stage_detail}
                        </p>
                      </div>
                      <div className="flex shrink-0 items-center gap-2">
                        {watchHref ? (
                          <Button asChild size="xs">
                            <a href={watchHref}>
                              <Play className="h-3 w-3" />
                              Watch Now
                            </a>
                          </Button>
                        ) : (
                          <Button
                            type="button"
                            size="xs"
                            variant={item.is_following ? "secondary" : "outline"}
                            disabled={followBusyKey === busyKey}
                            onClick={() => void handleToggleFollow(item)}
                          >
                            {item.is_following ? (
                              <>
                                <BellOff className="h-3 w-3" />
                                Following
                              </>
                            ) : (
                              <>
                                <Bell className="h-3 w-3" />
                                Follow
                              </>
                            )}
                          </Button>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          )}
        </CardContent>
        </Card>
      )}
      {/* Active Passes */}
      {activePasses.length > 0 && (
        <Card className="border-primary/30">
          <CardHeader className="pb-3">
            <CardTitle className="flex items-center gap-2 text-base">
              <Timer className="text-primary h-4 w-4" />
              Active {terms.pass_plural}
              <Badge variant="default" className="tabular-nums">
                {activePasses.length}
              </Badge>
            </CardTitle>
            <CardDescription>
              Temporary title unlocks or boosts currently active on your profile.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-2.5">
            {activePasses.map((pass) => (
              <div
                key={pass.id}
                className="border-border bg-surface/50 flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5 text-sm"
              >
                <div className="min-w-0">
                  <div className="font-semibold">
                    {pass.title_name || pass.label || terms.pass_singular}
                  </div>
                  <div className="text-muted-foreground text-xs">{pass.summary}</div>
                </div>
                <Badge variant="info" className="tabular-nums">
                  Ends {formatExpiryRelative(pass.expires_at)}
                </Badge>
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      {/* Optional Time Reserve (no internal rule dropdown — server targets profile automatically!) */}
      {timeBank?.enabled && (
        <Card>
          <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <CardTitle className="flex items-center gap-2 text-base">
                <Coins className="text-primary h-4 w-4" />
                Your {terms.time_bank}
                <Badge variant="default" className="tabular-nums">
                  {formatMinutes(timeBank.balance_minutes)} saved
                </Badge>
              </CardTitle>
              <CardDescription>
                Redeem saved {terms.reward} or rollover minutes straight onto your profile — no rule
                selection needed.
              </CardDescription>
            </div>
            {qa.can_redeem_time_bank && (
              <Button
                type="button"
                size="sm"
                disabled={redeemingBank}
                onClick={onQuickRedeemBank}
              >
                <Coins className="h-3.5 w-3.5" />
                {redeemingBank ? "Redeeming..." : `Redeem +${formatMinutes(stepMins)}`}
              </Button>
            )}
          </CardHeader>
          {(timeBank.transactions ?? []).length > 0 && (
            <CardContent className="space-y-1.5">
              {(timeBank.transactions ?? []).slice(0, 6).map((tx) => (
                <div
                  key={tx.id}
                  className="border-border/60 bg-surface/40 flex items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs"
                >
                  <span className="truncate font-medium">
                    {formatBankTxLabel(tx, terms.time_bank, terms.reward)}
                  </span>
                  <div className="flex shrink-0 items-center gap-2 tabular-nums">
                    <span
                      className={
                        tx.minutes >= 0 ? "font-semibold text-emerald-400" : "text-muted-foreground"
                      }
                    >
                      {tx.minutes >= 0 ? `+${tx.minutes}m` : `${tx.minutes}m`}
                    </span>
                    <span className="text-muted-foreground">{formatRelativeTime(tx.timestamp)}</span>
                  </div>
                </div>
              ))}
            </CardContent>
          )}
        </Card>
      )}

      {/* My Asks */}
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex items-center gap-2 text-base">
              <MessageSquarePlus className="text-primary h-4 w-4" />
              My Requests
            </CardTitle>
            <CardDescription>
              Ask a {terms.manager_role} for more viewing time or a {terms.pass_singular}.
            </CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {qa.can_ask_extra_time && (
              <Button type="button" size="sm" onClick={onAskExtraTime}>
                <Clock className="h-3.5 w-3.5" />
                Ask for time
              </Button>
            )}
            {canTitlePass && (
              <Button type="button" size="sm" variant="outline" onClick={onAskTitlePass}>
                <Unlock className="h-3.5 w-3.5" />
                Ask for {terms.pass_singular}
              </Button>
            )}
            {qa.can_request_reward && timeBank?.enabled && onRequestReward && (
              <Button type="button" size="sm" variant="outline" onClick={onRequestReward}>
                <Coins className="h-3.5 w-3.5" />
                Request {terms.reward}
              </Button>
            )}
          </div>
        </CardHeader>
        <CardContent>
          {asks.length === 0 ? (
            <EmptyPanel
              icon={MessageSquarePlus}
              title="No requests sent yet"
              description="Need a few more minutes or want to watch a title above your profile's usual rating? Send a quick ask anytime."
            />
          ) : (
            <div className="space-y-2.5">
              {asks.map((ask) => {
                const meta = askStatusMeta(ask.status);
                const Icon = meta.icon;
                const isExtraTime = ask.kind === "extra_time";
                return (
                  <div
                    key={ask.id}
                    className="border-border bg-surface/50 flex flex-col gap-2 rounded-xl border p-3.5 sm:flex-row sm:items-center sm:justify-between"
                  >
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <Badge variant={meta.variant} className="text-[0.68rem]">
                          <Icon className="h-3 w-3" />
                          {meta.label}
                        </Badge>
                        <span className="text-sm font-semibold">
                          {isExtraTime
                            ? `+${ask.requested_minutes ?? 30}m extra viewing time`
                            : ask.kind === "reward_request"
                              ? ask.status === "approved" && (ask.credited_minutes ?? 0) > 0
                                ? `${terms.reward} request (+${ask.credited_minutes}m credited)`
                                : `${terms.reward} request: ${ask.reward_preset_label || ask.requested_note || ask.note || "Completed task"}`
                              : `${ask.duration_hours ?? 24}h ${terms.pass_singular} for "${ask.media_title || "title"}"`}
                        </span>
                        <span
                          className="text-muted-foreground text-xs tabular-nums"
                          title={formatDateTime(ask.created_at)}
                        >
                          {formatRelativeTime(ask.created_at)}
                        </span>
                      </div>
                      {ask.note && (
                        <p className="text-muted-foreground text-xs italic">&ldquo;{ask.note}&rdquo;</p>
                      )}
                      {ask.caveat && (
                        <p className="text-warning-label flex items-center gap-1.5 text-xs">
                          <Info className="h-3.5 w-3.5 shrink-0" />
                          <span>{ask.caveat}</span>
                        </p>
                      )}
                      {ask.status !== "pending" && (
                        <p className="text-muted-foreground text-xs">
                          {ask.status === "approved" ? "Approved" : "Declined"}
                          {ask.resolved_by_username ? ` by ${ask.resolved_by_username}` : ""}
                          {ask.manager_note ? ` · "${ask.manager_note}"` : ""}
                        </p>
                      )}
                    </div>

                    {ask.status === "pending" && (
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        disabled={cancellingAskId === ask.id}
                        onClick={() => onCancelAsk(ask)}
                        className="text-muted-foreground hover:text-destructive shrink-0"
                      >
                        <X className="h-3.5 w-3.5" />
                        Cancel
                      </Button>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Recent Decision Receipts (includes media request outcomes as well!) */}
      {receipts.length > 0 && (
        <Card>
          <CardHeader className="pb-3">
            <CardTitle className="text-base">Recent Decision Receipts</CardTitle>
            <CardDescription>
              Committed decisions for your time asks, {terms.pass_plural}, and media requests.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            {receipts.slice(0, 10).map((r) => (
              <div
                key={r.id}
                className="border-border/70 bg-surface/40 flex flex-col gap-1 rounded-xl border px-3.5 py-2.5 text-xs"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge
                      variant={
                        r.decision === "approved"
                          ? "success"
                          : r.decision === "preapproved"
                            ? "info"
                            : r.decision === "declined"
                              ? "dangerSoft"
                              : "secondary"
                      }
                      className="capitalize text-[0.65rem]"
                    >
                      {r.decision === "preapproved" ? "Pre-approved" : r.decision}
                    </Badge>
                    <span className="font-semibold text-foreground">{r.effective_result}</span>
                  </div>
                  <span className="text-muted-foreground tabular-nums">
                    {formatRelativeTime(r.decided_at)}
                  </span>
                </div>
                <div className="text-muted-foreground">
                  By {r.decided_by_username}
                  {r.reply_note ? ` · "${r.reply_note}"` : ""}
                </div>
                {r.caveat && (
                  <div className="text-warning-label flex items-center gap-1.5">
                    <Info className="h-3 w-3 shrink-0" />
                    <span>{r.caveat}</span>
                  </div>
                )}
              </div>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
