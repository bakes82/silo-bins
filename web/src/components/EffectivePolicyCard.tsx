import {
  AlertTriangle,
  CheckCircle2,
  Clock,
  HelpCircle,
  Hourglass,
  Info,
  MonitorSmartphone,
  Moon,
  RefreshCw,
  ShieldOff,
  Snowflake,
  Tv,
  type LucideIcon,
} from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type { EffectivePolicyStatus, TerminologyTerms } from "@/types";

interface ReasonVisual {
  icon: LucideIcon;
  badgeVariant: "success" | "warning" | "dangerSoft" | "info" | "secondary" | "outline";
  badgeLabel: string;
  accentClass: string;
  iconClass: string;
}

function resolvePolicyVisual(
  policy: EffectivePolicyStatus,
  terms: TerminologyTerms,
): ReasonVisual {
  switch (policy.reason_code) {
    case "allowed":
      return {
        icon: CheckCircle2,
        badgeVariant: "success",
        badgeLabel:
          policy.remaining_minutes !== null && policy.remaining_minutes <= 15
            ? "Almost up"
            : "Allowed",
        accentClass:
          policy.remaining_minutes !== null && policy.remaining_minutes <= 15
            ? "border-warning/30 bg-warning/8"
            : "border-emerald-500/25 bg-emerald-500/6",
        iconClass:
          policy.remaining_minutes !== null && policy.remaining_minutes <= 15
            ? "text-warning-label"
            : "text-emerald-400",
      };
    case "frozen":
      return {
        icon: Snowflake,
        badgeVariant: "info",
        badgeLabel: "Paused",
        accentClass: "border-info/35 bg-info/10",
        iconClass: "text-info-label",
      };
    case "bedtime":
      return {
        icon: Moon,
        badgeVariant: "dangerSoft",
        badgeLabel: terms.schedule_closed,
        accentClass: "border-destructive/30 bg-destructive/8",
        iconClass: "text-destructive-label",
      };
    case "daily_limit":
    case "weekend_limit":
    case "weekly_limit":
      return {
        icon: Hourglass,
        badgeVariant: "warning",
        badgeLabel: "Limit reached",
        accentClass: "border-warning/35 bg-warning/10",
        iconClass: "text-warning-label",
      };
    case "pool_full":
      return {
        icon: Tv,
        badgeVariant: "warning",
        badgeLabel: "Streams busy",
        accentClass: "border-warning/35 bg-warning/10",
        iconClass: "text-warning-label",
      };
    case "account_disabled":
      return {
        icon: ShieldOff,
        badgeVariant: "dangerSoft",
        badgeLabel: "Disabled",
        accentClass: "border-destructive/35 bg-destructive/10",
        iconClass: "text-destructive-label",
      };
    case "history_degraded":
    case "unknown":
      return {
        icon: AlertTriangle,
        badgeVariant: "warning",
        badgeLabel: "Unavailable",
        accentClass: "border-warning/35 bg-warning/10",
        iconClass: "text-warning-label",
      };
    default:
      // Graceful degradation for unknown future server reason codes.
      return {
        icon: HelpCircle,
        badgeVariant:
          policy.status === "allowed"
            ? "success"
            : policy.status === "degraded"
              ? "warning"
              : "secondary",
        badgeLabel:
          policy.status === "allowed"
            ? "Allowed"
            : policy.status === "degraded"
              ? "Check status"
              : "Restricted",
        accentClass: "border-border bg-surface/60",
        iconClass: "text-muted-foreground",
      };
  }
}

interface EffectivePolicyCardProps {
  policy: EffectivePolicyStatus;
  variant?: "full" | "compact";
  onAskExtraTime?: () => void;
  onViewDevices?: () => void;
  onRetry?: () => void;
  retrying?: boolean;
  className?: string;
}

export function EffectivePolicyCard({
  policy,
  variant = "full",
  onAskExtraTime,
  onViewDevices,
  onRetry,
  retrying = false,
  className,
}: EffectivePolicyCardProps) {
  const { terms } = useTerms();
  const visual = resolvePolicyVisual(policy, terms);
  const Icon = visual.icon;
  const headline = policy.headline?.trim() || "Playback status";
  const detail = policy.detail?.trim() || "";

  if (variant === "compact") {
    return (
      <div
        className={cn(
          "flex flex-col gap-1 rounded-xl border px-3 py-2.5 text-xs transition-colors",
          visual.accentClass,
          className,
        )}
      >
        <div className="flex flex-wrap items-center justify-between gap-1.5">
          <div className="flex min-w-0 items-center gap-1.5">
            <Icon className={cn("h-3.5 w-3.5 shrink-0", visual.iconClass)} aria-hidden="true" />
            <span className="text-foreground truncate text-[0.8125rem] font-semibold">
              {headline}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {policy.freshness === "degraded" && (
              <Badge variant="warning" className="px-1.5 py-0 text-[0.625rem]">
                Check failed
              </Badge>
            )}
            <Badge variant={visual.badgeVariant} className="px-1.5 py-0 text-[0.65rem]">
              {visual.badgeLabel}
            </Badge>
          </div>
        </div>
        {detail && <p className="text-muted-foreground leading-relaxed">{detail}</p>}
      </div>
    );
  }

  const showAskAction =
    policy.next_action === "ask_extra_time" && policy.extra_time_helps && Boolean(onAskExtraTime);
  const showDevicesAction =
    policy.next_action === "view_my_devices" && Boolean(onViewDevices);
  const showRetryAction = policy.next_action === "retry" && Boolean(onRetry);

  return (
    <div
      role="status"
      aria-live="polite"
      className={cn(
        "flex flex-col gap-3 rounded-2xl border p-4 sm:flex-row sm:items-center sm:justify-between",
        visual.accentClass,
        className,
      )}
    >
      <div className="flex min-w-0 items-start gap-3">
        <div
          className={cn(
            "bg-background/80 border-border/70 mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border",
            visual.iconClass,
          )}
        >
          <Icon className="h-4.5 w-4.5" aria-hidden="true" />
        </div>
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-foreground text-sm font-semibold">{headline}</span>
            <Badge variant={visual.badgeVariant} className="text-[0.68rem]">
              {visual.badgeLabel}
            </Badge>
            {policy.freshness === "degraded" && (
              <Badge variant="outline" className="text-[0.65rem]">
                Status check degraded
              </Badge>
            )}
            {policy.freshness === "cached" && (
              <Badge variant="outline" className="text-[0.65rem]">
                Cached
              </Badge>
            )}
          </div>
          {detail && <p className="text-muted-foreground text-xs leading-relaxed">{detail}</p>}
          {policy.extra_time_caveat && policy.status === "blocked" && !policy.extra_time_helps && (
            <p className="text-muted-foreground flex items-center gap-1.5 text-[0.72rem]">
              <Info className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
              <span>{policy.extra_time_caveat}</span>
            </p>
          )}
          {policy.status !== "allowed" && policy.correlation_id && (
            <p className="text-muted-foreground/80 font-mono text-[0.65rem]">
              Ref: {policy.correlation_id}
            </p>
          )}
        </div>
      </div>

      {(showAskAction || showDevicesAction || showRetryAction) && (
        <div className="flex shrink-0 flex-wrap items-center gap-2">
          {showAskAction && (
            <Button type="button" size="sm" onClick={onAskExtraTime}>
              <Clock className="h-3.5 w-3.5" />
              {policy.next_action_label || "Ask for extra time"}
            </Button>
          )}
          {showDevicesAction && (
            <Button type="button" size="sm" variant="secondary" onClick={onViewDevices}>
              <MonitorSmartphone className="h-3.5 w-3.5" />
              {policy.next_action_label || "View my devices"}
            </Button>
          )}
          {showRetryAction && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={retrying}
              onClick={onRetry}
            >
              <RefreshCw className={cn("h-3.5 w-3.5", retrying && "animate-spin")} />
              {policy.next_action_label || "Refresh status"}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}
