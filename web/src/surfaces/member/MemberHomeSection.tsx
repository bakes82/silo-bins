import {
  CheckCircle2,
  Clock,
  Coins,
  ExternalLink,
  Film,
  Gift,
  HelpCircle,
  Info,
  ListChecks,
  MessageSquarePlus,
  Sparkles,
  Tv,
  Unlock,
  XCircle,
} from "lucide-react";
import { useState } from "react";

import { EffectivePolicyCard } from "@/components/EffectivePolicyCard";
import { ServiceStatusBanner } from "@/components/ServiceStatusBanner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  formatDateTime,
  formatMinutes,
  formatRelativeTime,
  safeHttpUrl,
} from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type { DecisionReceipt, MyBinStatusView, NewArrivalItem } from "@/types";

interface MemberHomeSectionProps {
  status: MyBinStatusView;
  redeemingBank: boolean;
  completingOnboarding: boolean;
  onAskExtraTime: () => void;
  onAskTitlePass: () => void;
  onRequestReward?: () => void;
  onOpenPlaybackHelp?: () => void;
  onQuickRedeemBank: () => void;
  onOpenRequestsTab: () => void;
  onOpenDevicesTab: () => void;
  onOpenLibraryTab: () => void;
  onCompleteOnboarding: (completed: boolean) => void;
  onRefresh: () => void;
  refreshing: boolean;
}

function safePosterSrc(raw: string | undefined | null): string | null {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return null;
  if (trimmed.startsWith("/") && !trimmed.startsWith("//")) return trimmed;
  return safeHttpUrl(trimmed);
}

function formatArrivalRelative(iso: string | undefined | null): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const now = new Date();
  const sameLocalDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();
  if (sameLocalDay) return "Today";
  const diffDays = Math.floor((now.getTime() - d.getTime()) / (1000 * 60 * 60 * 24));
  if (diffDays <= 0) return "Today";
  if (diffDays < 14) return `${diffDays}d ago`;
  return formatRelativeTime(iso);
}

function formatArrivalMediaLabel(item: NewArrivalItem): {
  label: string;
  episodeCode: string | null;
  isTv: boolean;
} {
  const t = (item.type ?? "").trim().toLowerCase();
  const hasEpisodeNums =
    typeof item.season_number === "number" &&
    item.season_number > 0 &&
    typeof item.episode_number === "number" &&
    item.episode_number > 0;
  const episodeCode = hasEpisodeNums ? `S${item.season_number}E${item.episode_number}` : null;
  if (t === "episode" || hasEpisodeNums) {
    return { label: "Episode", episodeCode, isTv: true };
  }
  if (t === "series" || t === "tv" || t === "show") {
    return { label: "Series", episodeCode: null, isTv: true };
  }
  return { label: "Movie", episodeCode: null, isTv: false };
}

function NewArrivalCard({ item }: { item: NewArrivalItem }) {
  const [imgFailed, setImgFailed] = useState(false);
  const posterSrc = safePosterSrc(item.poster_url);
  const mediaMeta = formatArrivalMediaLabel(item);
  const FallbackIcon = mediaMeta.isTv ? Tv : Film;
  const title = item.display_title?.trim() || item.title;
  const addedLabel = formatArrivalRelative(item.added_at);

  return (
    <div className="border-border bg-surface/40 flex w-40 shrink-0 snap-start flex-col overflow-hidden rounded-xl border transition-transform duration-200 hover:-translate-y-0.5 sm:w-44">
      <div className="bg-surface/80 relative aspect-[2/3] w-full overflow-hidden">
        {posterSrc && !imgFailed ? (
          <img
            src={posterSrc}
            alt={title}
            loading="lazy"
            onError={() => setImgFailed(true)}
            className="h-full w-full object-cover"
          />
        ) : (
          <div className="from-chart-1/15 via-surface to-chart-2/15 flex h-full w-full flex-col items-center justify-center gap-2 bg-gradient-to-br p-4 text-center">
            <div className="border-border/70 bg-background/70 text-muted-foreground flex h-11 w-11 items-center justify-center rounded-xl border">
              <FallbackIcon className="h-5 w-5" />
            </div>
            <span className="text-muted-foreground line-clamp-2 text-[0.7rem] font-medium">
              {title}
            </span>
          </div>
        )}
        <div className="pointer-events-none absolute inset-x-2 top-2 flex items-start justify-between gap-1.5">
          <Badge
            variant="secondary"
            className="bg-background/85 text-foreground border-border/60 px-1.5 py-0 text-[0.65rem] backdrop-blur-sm"
          >
            {mediaMeta.episodeCode
              ? `${mediaMeta.label} · ${mediaMeta.episodeCode}`
              : mediaMeta.label}
          </Badge>
          {item.content_rating && (
            <Badge
              variant="outline"
              className="bg-background/85 text-foreground border-border/70 px-1.5 py-0 text-[0.65rem] backdrop-blur-sm"
            >
              {item.content_rating}
            </Badge>
          )}
        </div>
      </div>

      <div className="flex flex-1 flex-col justify-between gap-1.5 p-2.5">
        <div className="space-y-0.5">
          <div className="line-clamp-2 text-xs font-semibold leading-snug" title={title}>
            {title}
          </div>
          {item.series_title &&
            !title.toLowerCase().includes(item.series_title.toLowerCase()) && (
              <div className="text-muted-foreground truncate text-[0.68rem]">
                {item.series_title}
              </div>
            )}
        </div>
        <div className="text-muted-foreground flex items-center justify-between gap-1 pt-0.5 text-[0.68rem] tabular-nums">
          <span>{item.year ? item.year : mediaMeta.label}</span>
          {addedLabel && (
            <span title={formatDateTime(item.added_at)} className="font-medium">
              {addedLabel}
            </span>
          )}
        </div>
      </div>
    </div>
  );
}

function receiptTone(receipt: DecisionReceipt) {
  switch (receipt.decision) {
    case "approved":
      return {
        variant: "success" as const,
        icon: CheckCircle2,
        label: "Approved",
        border: "border-emerald-500/30 bg-emerald-500/6",
      };
    case "preapproved":
      return {
        variant: "info" as const,
        icon: CheckCircle2,
        label: "Pre-approved",
        border: "border-info/30 bg-info/8",
      };
    case "declined":
      return {
        variant: "dangerSoft" as const,
        icon: XCircle,
        label: "Declined",
        border: "border-destructive/30 bg-destructive/6",
      };
    default:
      return {
        variant: "secondary" as const,
        icon: Info,
        label: receipt.decision,
        border: "border-border bg-surface/50",
      };
  }
}

export function MemberHomeSection({
  status,
  redeemingBank,
  completingOnboarding,
  onAskExtraTime,
  onAskTitlePass,
  onRequestReward,
  onOpenPlaybackHelp,
  onQuickRedeemBank,
  onOpenRequestsTab,
  onOpenDevicesTab,
  onOpenLibraryTab,
  onCompleteOnboarding,
  onRefresh,
  refreshing,
}: MemberHomeSectionProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canArrivals = hasCap("catalog_read");
  const canTitlePass = canArrivals && hasCap("profiles");
  const policy = status.effective_policy;
  const qa = status.quick_actions;
  const newThisWeek = status.new_this_week ?? [];
  const pendingAsksCount = (status.my_asks ?? []).filter((a) => a.status === "pending").length;
  const activePassesCount = (status.active_passes ?? []).length;
  const latestReceipt = status.latest_receipt;
  const onboarding = status.onboarding;
  const showOnboarding = Boolean(onboarding?.config?.enabled && !onboarding.completed);

  const hasTimeControls = (status.time_statuses ?? []).length > 0;
  const stepMins = qa.redeem_step_minutes || 15;

  return (
    <div className="space-y-5">
      {/* HH-18: Concise informational maintenance & degraded-controls notices */}
      <ServiceStatusBanner status={status.service_status} />

      {/* 1. Single Authoritative Effective Policy Card (HH-07) */}
      {policy && (
        <EffectivePolicyCard
          policy={policy}
          onAskExtraTime={qa.can_ask_extra_time ? onAskExtraTime : undefined}
          onViewDevices={onOpenDevicesTab}
          onRetry={onRefresh}
          retrying={refreshing}
        />
      )}

      {/* 2. Simple Primary Actions (zero internal rule dropdowns or child-clutter for adults!) */}
      <div className="flex flex-wrap items-center gap-2.5">
        {qa.can_ask_extra_time && (
          <Button type="button" onClick={onAskExtraTime}>
            <Clock className="h-4 w-4" />
            Ask for more time
          </Button>
        )}

        {qa.can_redeem_time_bank && (
          <Button
            type="button"
            variant="secondary"
            disabled={redeemingBank}
            onClick={onQuickRedeemBank}
          >
            <Coins className="h-4 w-4" />
            {redeemingBank
              ? "Adding time..."
              : `Redeem +${formatMinutes(stepMins)} from ${terms.time_bank} (${formatMinutes(qa.bank_balance_minutes ?? 0)} saved)`}
          </Button>
        )}

        {canTitlePass && qa.can_ask_title_pass && (
          <Button
            type="button"
            variant={qa.can_ask_extra_time || qa.can_redeem_time_bank ? "outline" : "default"}
            onClick={onAskTitlePass}
          >
            <Unlock className="h-4 w-4" />
            Ask for {terms.pass_singular}
          </Button>
        )}

        {/* HH-21: Optional Reward Request — completely hidden when reserve rewards are disabled */}
        {status.time_bank?.enabled && qa.can_request_reward && onRequestReward && (
          <Button type="button" variant="outline" onClick={onRequestReward}>
            <Gift className="h-4 w-4" />
            Request {terms.reward}
          </Button>
        )}

        {/* HH-20: Calm Playback Help Entry Point */}
        {onOpenPlaybackHelp && (
          <Button type="button" variant="ghost" size="sm" onClick={onOpenPlaybackHelp}>
            <HelpCircle className="h-3.5 w-3.5" />
            Something isn&apos;t working?
          </Button>
        )}

        {(pendingAsksCount > 0 || activePassesCount > 0) && (
          <Button type="button" variant="ghost" size="sm" onClick={onOpenRequestsTab}>
            <MessageSquarePlus className="h-3.5 w-3.5" />
            {pendingAsksCount > 0
              ? `${pendingAsksCount} pending request${pendingAsksCount === 1 ? "" : "s"}`
              : `${activePassesCount} active ${activePassesCount === 1 ? terms.pass_singular : terms.pass_plural}`}
          </Button>
        )}
      </div>

      {/* Show clear bedtime caveat only when time rules exist and extra time won't help */}
      {hasTimeControls &&
        policy &&
        policy.status === "blocked" &&
        !policy.extra_time_helps &&
        policy.extra_time_caveat && (
          <p className="text-muted-foreground flex items-center gap-1.5 text-xs">
            <Info className="h-3.5 w-3.5 shrink-0" />
            <span>{policy.extra_time_caveat}</span>
          </p>
        )}

      {/* 3. Latest Request Outcome Receipt (HH-04) */}
      {latestReceipt && (
        <Card className={cn(receiptTone(latestReceipt).border)}>
          <CardContent className="flex flex-col gap-2 p-4 sm:flex-row sm:items-center sm:justify-between">
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-xs font-semibold tracking-wider uppercase text-muted-foreground">
                  Latest request outcome
                </span>
                <Badge variant={receiptTone(latestReceipt).variant} className="text-[0.68rem]">
                  {receiptTone(latestReceipt).label}
                </Badge>
                <span className="text-muted-foreground text-xs tabular-nums">
                  {formatRelativeTime(latestReceipt.decided_at)}
                </span>
              </div>
              <p className="text-foreground text-sm font-semibold">
                {latestReceipt.effective_result || latestReceipt.subject}
              </p>
              <p className="text-muted-foreground text-xs">
                Decided by <strong className="text-foreground">{latestReceipt.decided_by_username}</strong>
                {latestReceipt.reply_note ? ` · "${latestReceipt.reply_note}"` : ""}
              </p>
              {latestReceipt.caveat && (
                <p className="text-warning-label flex items-center gap-1.5 text-xs">
                  <Info className="h-3.5 w-3.5 shrink-0" />
                  <span>{latestReceipt.caveat}</span>
                </p>
              )}
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={onOpenRequestsTab}
              className="shrink-0"
            >
              View history
            </Button>
          </CardContent>
        </Card>
      )}

      {/* Optional compact welcome / house-rules card for brand-new members */}
      {showOnboarding && onboarding && (
        <Card className="border-primary/25 bg-primary/[0.03]">
          <CardHeader className="pb-2">
            <CardTitle className="flex items-center gap-2 text-base">
              <ListChecks className="text-primary h-4 w-4" />
              {onboarding.config.headline || `Welcome to ${status.bin.name}`}
            </CardTitle>
            {onboarding.config.welcome_message && (
              <CardDescription>{onboarding.config.welcome_message}</CardDescription>
            )}
          </CardHeader>
          <CardContent className="space-y-3">
            {(onboarding.config.house_rules ?? []).length > 0 && (
              <ul className="text-muted-foreground space-y-1 text-xs">
                {(onboarding.config.house_rules ?? []).map((rule, idx) => (
                  <li key={idx}>• {rule}</li>
                ))}
              </ul>
            )}
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                size="sm"
                disabled={completingOnboarding}
                onClick={() => onCompleteOnboarding(true)}
              >
                <CheckCircle2 className="h-3.5 w-3.5" />
                {completingOnboarding ? "Saving..." : "Got it"}
              </Button>
              {(onboarding.config.custom_app_links ?? []).map((lnk, idx) => {
                const safe = safeHttpUrl(lnk.url);
                if (!safe) return null;
                return (
                  <Button key={idx} size="sm" variant="outline" asChild>
                    <a href={safe} target="_blank" rel="noopener noreferrer">
                      <ExternalLink className="h-3.5 w-3.5" />
                      {lnk.label}
                    </a>
                  </Button>
                );
              })}
            </div>
          </CardContent>
        </Card>
      )}

      {/* 4. New Arrivals (profile-filtered arrivals) */}
      {canArrivals && (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between gap-2 pb-3">
            <div>
              <CardTitle className="flex items-center gap-2 text-base">
                <Sparkles className="text-primary h-4 w-4" />
                {terms.new_arrivals}
              </CardTitle>
              <CardDescription>
                Recent movies and episodes available to your profile.
              </CardDescription>
            </div>
            <Button type="button" size="xs" variant="ghost" onClick={onOpenLibraryTab}>
              {terms.insights} &amp; {terms.collection_plural}
            </Button>
          </CardHeader>
          <CardContent>
            {newThisWeek.length === 0 ? (
              <p className="text-muted-foreground py-4 text-xs">
                Nothing newly added in the last 7 days for your profile yet — check back soon or open{" "}
                {terms.insights} &amp; {terms.collection_plural} to explore curated shelves.
              </p>
            ) : (
              <div className="flex snap-x snap-mandatory gap-3 overflow-x-auto pb-2">
                {newThisWeek.map((item) => (
                  <NewArrivalCard key={item.content_id} item={item} />
                ))}
              </div>
            )}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
