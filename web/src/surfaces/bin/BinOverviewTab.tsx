import {
  Activity,
  AlertTriangle,
  ArrowRight,
  Check,
  ChevronDown,
  ChevronUp,
  Clapperboard,
  Clock,
  Cpu,
  FileClock,
  Film,
  Inbox,
  Loader2,
  Megaphone,
  MessageSquare,
  MonitorSmartphone,
  Pause,
  Pencil,
  Play,
  Plus,
  Radio,
  RefreshCw,
  Send,
  Shield,
  ShieldCheck,
  Snowflake,
  Square,
  Tv,
  Users,
  X,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { EffectivePolicyCard } from "@/components/EffectivePolicyCard";
import { ServiceStatusBanner } from "@/components/ServiceStatusBanner";
import { PageHeader } from "@/components/page/PageHeader";
import { EmptyPanel, KpiCard } from "@/components/StateScreens";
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import {
  formatAuditDetail,
  formatDateTime,
  formatEvictionPolicy,
  formatLimit,
  formatRelativeTime,
  formatRemaining,
  pct,
} from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import { deviceCategoryMeta } from "@/surfaces/bin/BinDevicesPanel";
import { HouseholdActivityCard } from "@/surfaces/bin/HouseholdActivityCard";
import { MovieNightDialog } from "@/surfaces/bin/MovieNightDialog";
import type {
  BinOverview,
  FinishCurrentItemException,
  HouseholdAlert,
  HouseholdPersonCard,
  HouseholdSummary,
  LiveBinSession,
  MemberAsk,
  MovieNightEvent,
} from "@/types";

const BROADCAST_PRESETS = [
  "Group watch session starting soon!",
  "Server maintenance in 5 min",
  "Wrapping up for the night",
] as const;

function createOperationId(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `op_${crypto.randomUUID()}`;
  }
  return `op_${Date.now()}_${Math.random().toString(36).slice(2, 10)}`;
}

function formatClockInTimezone(date: Date, timeZone?: string): string {
  try {
    return new Intl.DateTimeFormat(undefined, {
      hour: "numeric",
      minute: "2-digit",
      timeZone: timeZone || undefined,
    }).format(date);
  } catch {
    return date.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
  }
}

function minutesUntilTomorrowMorning(now: Date): number {
  const next = new Date(now);
  next.setDate(next.getDate() + 1);
  next.setHours(7, 0, 0, 0);
  const diffMin = Math.round((next.getTime() - now.getTime()) / 60_000);
  return Math.max(60, Math.min(1440, diffMin));
}

interface PausePresetOption {
  id: string;
  label: string;
  minutes: number;
  sublabel: string;
}

function buildPausePresets(timeZone?: string): PausePresetOption[] {
  const now = new Date();
  const in30 = new Date(now.getTime() + 30 * 60_000);
  const in60 = new Date(now.getTime() + 60 * 60_000);
  const in120 = new Date(now.getTime() + 120 * 60_000);
  const untilTomorrowMin = minutesUntilTomorrowMorning(now);
  const tomorrow = new Date(now.getTime() + untilTomorrowMin * 60_000);

  return [
    {
      id: "30m",
      label: "30 minutes",
      minutes: 30,
      sublabel: `Until ${formatClockInTimezone(in30, timeZone)}`,
    },
    {
      id: "60m",
      label: "1 hour",
      minutes: 60,
      sublabel: `Until ${formatClockInTimezone(in60, timeZone)}`,
    },
    {
      id: "120m",
      label: "2 hours",
      minutes: 120,
      sublabel: `Until ${formatClockInTimezone(in120, timeZone)}`,
    },
    {
      id: "tomorrow",
      label: "Until tomorrow",
      minutes: untilTomorrowMin,
      sublabel: `Until ${formatClockInTimezone(tomorrow, timeZone)} tomorrow`,
    },
    {
      id: "indefinite",
      label: "Until I resume",
      minutes: -1,
      sublabel: "Stays paused until you tap End Pause",
    },
  ];
}

interface BinOverviewTabProps {
  overview: BinOverview;
  summary: HouseholdSummary | null;
  summaryLoading?: boolean;
  summaryError?: string | null;
  isAdmin: boolean;
  refreshing: boolean;
  onRefresh: () => Promise<void> | void;
  onPersonUpdated?: (person: HouseholdPersonCard) => void;
  onOpenRequests?: () => void;
  onOpenDevices?: () => void;
  onOpenTimeControls?: () => void;
  onOpenPasses?: () => void;
  onOpenCollections?: () => void;
  onOpenActivityFeed?: () => void;
  onInspectKilledStreams?: () => void;
}

export function BinOverviewTab({
  overview,
  summary,
  summaryLoading = false,
  summaryError = null,
  isAdmin,
  refreshing,
  onRefresh,
  onPersonUpdated,
  onOpenRequests,
  onOpenDevices,
  onOpenTimeControls,
  onOpenPasses,
  onOpenCollections,
  onOpenActivityFeed,
  onInspectKilledStreams,
}: BinOverviewTabProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canSessionsControl = hasCap("sessions_control");
  const canSessionsSummary = hasCap("monitor_read") || hasCap("sessions_summary");
  const canPersistentPause = canSessionsControl && canSessionsSummary;
  const canGroupWatchPassScope = hasCap("catalog_read") && hasCap("profiles");
  const { bin, parent_group: parent } = overview;
  const liveSessions = canSessionsSummary ? overview.live_sessions ?? [] : [];
  const members = overview.members ?? [];
  const subGroups = overview.sub_groups ?? [];
  const recentAudit = overview.recent_audit ?? [];
  const isHelper = (summary?.viewer_role ?? overview.viewer_role) === "helper";
  const isReadOnly = summary ? summary.read_only : overview.read_only_profile;

  const people = summary?.people ?? [];
  const pendingAsks = summary?.pending_approvals?.asks ?? [];
  const pendingMediaReqs = summary?.pending_approvals?.media_requests ?? [];
  const pendingRequestsCount =
    summary?.pending_approvals?.media_requests?.length ?? overview.pending_requests_count ?? 0;
  const pendingAsksCount =
    summary?.pending_approvals?.asks?.length ?? overview.pending_asks_count ?? 0;
  const pendingActionCount =
    summary?.pending_approvals?.pending_count ?? pendingRequestsCount + pendingAsksCount;
  const alerts = summary?.needs_attention ?? [];

  const canControlStreams =
    !isReadOnly &&
    canSessionsControl &&
    (summary ? summary.capabilities.can_stop_streams : isAdmin || bin.allow_stop_streams);
  const canStartGroupWatchPass = canControlStreams && canGroupWatchPassScope;
  const canRenameDevices = !isReadOnly;
  const finishEpisodeSupported = Boolean(summary?.capabilities.finish_episode_supported);
  const activeMovieNights = useMemo(
    () => (summary?.movie_nights ?? []).filter((m) => m.status === "active"),
    [summary?.movie_nights],
  );
  const activeFinishExceptions = useMemo(
    () => (summary?.finish_exceptions ?? []).filter((ex) => ex.status === "active"),
    [summary?.finish_exceptions],
  );

  const [movieNightOpen, setMovieNightOpen] = useState(false);
  const [endingMovieNightId, setEndingMovieNightId] = useState<string | null>(null);
  const [finishingKey, setFinishingKey] = useState<string | null>(null);
  const [revokingFinishId, setRevokingFinishId] = useState<string | null>(null);

  // Collapsible Capacity & Diagnostics (default collapsed for calm household focus)
  const [diagnosticsOpen, setDiagnosticsOpen] = useState(false);

  // Per-person quick-action busy state & recent caveats
  const [busyActionKey, setBusyActionKey] = useState<string | null>(null);
  const [cardCaveatByKey, setCardCaveatByKey] = useState<Record<string, string>>({});

  // Inline Member Ask approval state
  const [resolvingAskId, setResolvingAskId] = useState<string | null>(null);

  // Pause dialog state
  const [pauseTarget, setPauseTarget] = useState<HouseholdPersonCard | null>(null);
  const [pausePresetId, setPausePresetId] = useState("30m");
  const [pauseNote, setPauseNote] = useState("");
  const [pauseBusy, setPauseBusy] = useState(false);

  useEffect(() => {
    if (!canPersistentPause) {
      setPauseTarget(null);
      setPauseNote("");
    }
  }, [canPersistentPause]);

  // Existing diagnostics dialogs
  const [msgTarget, setMsgTarget] = useState<LiveBinSession | null>(null);
  const [msgText, setMsgText] = useState("");
  const [msgBusy, setMsgBusy] = useState(false);

  const [stopTarget, setStopTarget] = useState<LiveBinSession | null>(null);
  const [stopReason, setStopReason] = useState("");
  const [stopBusy, setStopBusy] = useState(false);

  const [renameTarget, setRenameTarget] = useState<LiveBinSession | null>(null);
  const [renameValue, setRenameValue] = useState("");
  const [renameBusy, setRenameBusy] = useState(false);

  const [broadcastOpen, setBroadcastOpen] = useState(false);
  const [broadcastTargetGroup, setBroadcastTargetGroup] = useState("0");
  const [broadcastMsg, setBroadcastMsg] = useState("");
  const [broadcastBusy, setBroadcastBusy] = useState(false);

  const pausePresets = useMemo(
    () => buildPausePresets(pauseTarget?.effective_policy?.timezone),
    [pauseTarget?.effective_policy?.timezone, pauseTarget?.target_key],
  );
  const selectedPausePreset =
    pausePresets.find((p) => p.id === pausePresetId) ?? pausePresets[0];

  const recentKilledCount = useMemo(
    () =>
      recentAudit.filter((entry) => {
        const action = (entry.action || "").toLowerCase();
        return (
          action === "session.stop" ||
          action === "member.sign_out_all" ||
          (action.startsWith("time_control.") && action.endsWith("_stop"))
        );
      }).length,
    [recentAudit],
  );

  const memberGroupById = useMemo(() => {
    const map = new Map<string, string>();
    for (const m of members) {
      map.set(String(m.id), m.access_group_id || parent.id);
    }
    return map;
  }, [members, parent.id]);

  const countMatchingStreams = (targetId: string): number => {
    if (targetId === "0") {
      return liveSessions.length > 0 ? liveSessions.length : overview.active_streams;
    }
    const targetSub = subGroups.find((sg) => sg.id === targetId);
    return liveSessions.filter((sess) => {
      const gid = memberGroupById.get(String(sess.user_id));
      if (gid) return gid === targetId;
      return Boolean(targetSub && sess.sub_group_name === targetSub.name);
    }).length;
  };

  const selectedBroadcastStreamCount = countMatchingStreams(broadcastTargetGroup);

  async function handleQuickAddTime(person: HouseholdPersonCard, minutes: number) {
    const actionKey = `${person.target_key}:add:${minutes}`;
    if (busyActionKey) return;
    setBusyActionKey(actionKey);
    try {
      const res = await api.executeHouseholdQuickAction(bin.id, {
        user_id: person.user_id,
        profile_id: person.profile_id || undefined,
        action: "add_time",
        minutes,
        operation_id: createOperationId(),
      });
      onPersonUpdated?.(res.person);
      if (res.caveat) {
        setCardCaveatByKey((prev) => ({ ...prev, [person.target_key]: res.caveat! }));
        toast.warning(res.message, { description: res.caveat });
      } else {
        setCardCaveatByKey((prev) => {
          if (!prev[person.target_key]) return prev;
          const next = { ...prev };
          delete next[person.target_key];
          return next;
        });
        toast.success(res.message);
      }
      void onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, `Could not add time for ${person.display_name}.`));
    } finally {
      setBusyActionKey(null);
    }
  }

  async function handleQuickUnpause(person: HouseholdPersonCard) {
    const actionKey = `${person.target_key}:unpause`;
    if (!canPersistentPause || busyActionKey) return;
    setBusyActionKey(actionKey);
    try {
      const res = await api.executeHouseholdQuickAction(bin.id, {
        user_id: person.user_id,
        profile_id: person.profile_id || undefined,
        action: "unpause",
        operation_id: createOperationId(),
      });
      onPersonUpdated?.(res.person);
      setCardCaveatByKey((prev) => {
        const next = { ...prev };
        if (res.caveat) next[person.target_key] = res.caveat;
        else delete next[person.target_key];
        return next;
      });
      if (res.caveat) {
        toast.info(res.message, { description: res.caveat });
      } else {
        toast.success(res.message);
      }
      void onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, `Could not resume ${person.display_name}.`));
    } finally {
      setBusyActionKey(null);
    }
  }

  function openPauseDialog(person: HouseholdPersonCard) {
    if (!canPersistentPause) return;
    setPauseTarget(person);
    setPausePresetId("30m");
    setPauseNote("");
  }

  async function handleConfirmPause(e: React.FormEvent) {
    e.preventDefault();
    if (!canPersistentPause || !pauseTarget || pauseBusy) return;
    setPauseBusy(true);
    try {
      const res = await api.executeHouseholdQuickAction(bin.id, {
        user_id: pauseTarget.user_id,
        profile_id: pauseTarget.profile_id || undefined,
        action: "pause",
        minutes: selectedPausePreset.minutes,
        note: pauseNote.trim() || undefined,
        operation_id: createOperationId(),
      });
      onPersonUpdated?.(res.person);
      setCardCaveatByKey((prev) => {
        if (!prev[pauseTarget.target_key]) return prev;
        const next = { ...prev };
        delete next[pauseTarget.target_key];
        return next;
      });
      toast.success(res.message);
      setPauseTarget(null);
      setPauseNote("");
      void onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, `Could not pause ${pauseTarget.display_name}.`));
    } finally {
      setPauseBusy(false);
    }
  }

  async function handleQuickApproveAsk(ask: MemberAsk) {
    if (resolvingAskId) return;
    setResolvingAskId(ask.id);
    try {
      await api.approveBinMemberAsk(
        bin.id,
        ask.id,
        ask.kind === "reward_request" ? { reward_minutes: 15 } : {},
      );
      toast.success(
        ask.kind === "extra_time"
          ? `Approved +${ask.requested_minutes || 30}m for ${ask.profile_name || ask.username}.`
          : ask.kind === "reward_request"
            ? `Approved +15m ${terms.reward.toLowerCase()} for ${ask.profile_name || ask.username}.`
            : `Approved ${terms.pass_singular} for ${ask.profile_name || ask.username}.`,
      );
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to approve request."));
    } finally {
      setResolvingAskId(null);
    }
  }

  async function handleEndMovieNight(event: MovieNightEvent) {
    setEndingMovieNightId(event.id);
    try {
      await api.cancelMovieNight(bin.id, event.id);
      toast.success(`Ended ${terms.group_watch_pass} for "${event.media_title}".`);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to end ${terms.group_watch_pass}.`));
    } finally {
      setEndingMovieNightId(null);
    }
  }

  async function handleGrantFinishEpisode(person: HouseholdPersonCard) {
    const playing = (person.watching ?? []).find(
      (s) => s.state === "playing" && (s.remaining_seconds ?? 0) > 0 && s.media_item_id,
    );
    if (!playing) {
      toast.error("No active item with known runtime is playing for this person.");
      return;
    }
    setFinishingKey(person.target_key);
    try {
      await api.createFinishCurrentItemException(bin.id, {
        user_id: person.user_id,
        profile_id: person.profile_id || undefined,
        media_item_id: playing.media_item_id,
        media_title: playing.title,
        session_id: playing.session_id,
        device_id: playing.device_id,
        operation_id: createOperationId(),
      });
      toast.success(`Allowed ${person.display_name} to finish "${playing.title}", then stop.`);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not grant Finish Episode exception."));
    } finally {
      setFinishingKey(null);
    }
  }

  async function handleRevokeFinishException(ex: FinishCurrentItemException) {
    setRevokingFinishId(ex.id);
    try {
      await api.revokeFinishCurrentItemException(bin.id, ex.id);
      toast.success(`Revoked Finish Episode exception for ${ex.profile_name || ex.username}.`);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to revoke exception."));
    } finally {
      setRevokingFinishId(null);
    }
  }

  async function handleQuickDeclineAsk(ask: MemberAsk) {
    if (resolvingAskId) return;
    setResolvingAskId(ask.id);
    try {
      await api.declineBinMemberAsk(bin.id, ask.id, {});
      toast.info(`Declined request from ${ask.profile_name || ask.username}.`);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to decline request."));
    } finally {
      setResolvingAskId(null);
    }
  }

  function handleAlertAction(alert: HouseholdAlert) {
    switch (alert.action) {
      case "open_passes":
        onOpenPasses?.();
        break;
      case "open_collections":
        onOpenCollections?.();
        break;
      case "open_time_controls":
        onOpenTimeControls?.();
        break;
      default:
        onOpenRequests?.();
        break;
    }
  }

  function openBroadcastDialog() {
    setBroadcastTargetGroup("0");
    setBroadcastMsg("");
    setBroadcastOpen(true);
  }

  async function handleSendBroadcast(e: React.FormEvent) {
    e.preventDefault();
    const text = broadcastMsg.trim();
    if (!text) {
      toast.error("Broadcast message text is required.");
      return;
    }
    const targetNum = Number.parseInt(broadcastTargetGroup, 10) || 0;
    setBroadcastBusy(true);
    try {
      const res = await api.broadcastBinMessage(bin.id, {
        message: text,
        ...(targetNum > 0 ? { target_group_id: targetNum } : {}),
      });
      const recipients = (res.recipients ?? []).filter(Boolean);
      if (res.sent > 0) {
        const who = recipients.length > 0 ? ` (${recipients.join(", ")})` : "";
        toast.success(
          `Broadcast sent to ${res.sent} active stream${res.sent === 1 ? "" : "s"}${who}.`,
        );
      } else {
        toast.info("No active streams matched your broadcast target.");
      }
      setBroadcastOpen(false);
      setBroadcastMsg("");
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to send broadcast message."));
    } finally {
      setBroadcastBusy(false);
    }
  }

  async function handleSendMessage(e: React.FormEvent) {
    e.preventDefault();
    if (!msgTarget) return;
    const text = msgText.trim();
    if (!text) {
      toast.error("Message text is required.");
      return;
    }
    setMsgBusy(true);
    try {
      await api.messageBinSession(bin.id, msgTarget.session_id, text);
      toast.success(`Message sent to ${msgTarget.username}.`);
      setMsgTarget(null);
      setMsgText("");
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to send message."));
    } finally {
      setMsgBusy(false);
    }
  }

  async function handleStopSession(e: React.FormEvent) {
    e.preventDefault();
    if (!stopTarget) return;
    setStopBusy(true);
    try {
      await api.stopBinSession(bin.id, stopTarget.session_id, stopReason.trim());
      toast.success(`Stopped stream for ${stopTarget.username}.`);
      setStopTarget(null);
      setStopReason("");
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to stop session."));
    } finally {
      setStopBusy(false);
    }
  }

  async function handleRenameDevice(e: React.FormEvent) {
    e.preventDefault();
    if (!renameTarget?.device_key) return;
    setRenameBusy(true);
    try {
      const nextName = renameValue.trim();
      await api.updateBinDevice(bin.id, renameTarget.device_key, {
        nickname: nextName,
      });
      toast.success(
        nextName
          ? `Renamed device to "${nextName}".`
          : `Cleared nickname for ${renameTarget.client_name || "device"}.`,
      );
      setRenameTarget(null);
      setRenameValue("");
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to rename device."));
    } finally {
      setRenameBusy(false);
    }
  }

  const activeStreams = summary?.capacity?.active_streams ?? overview.active_streams;
  const maxStreams = summary?.capacity?.max_streams ?? parent.group_max_streams;
  const activeTranscodes = summary?.capacity?.active_transcodes ?? overview.active_transcodes;
  const maxTranscodes = summary?.capacity?.max_transcodes ?? parent.group_max_transcodes;
  const streamPct = pct(activeStreams, maxStreams);
  const transcodePct = pct(activeTranscodes, maxTranscodes);
  const accountsPct = pct(members.length, bin.max_accounts);
  const activeWatchingCount = people.filter((p) => (p.watching?.length ?? 0) > 0).length;

  const showNeedsAttention = pendingActionCount > 0 || alerts.length > 0 || Boolean(summaryError);

  return (
    <div className="space-y-6">
      {/* Calm Household Header */}
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            {isHelper ? (
              <Badge variant="info" className="gap-1">
                <ShieldCheck className="h-3 w-3" />
                {terms.helper_role}
              </Badge>
            ) : (
              <Badge variant="secondary">{terms.group_singular}</Badge>
            )}
            {summary?.observed_at && (
              <span
                className="text-muted-foreground text-xs"
                title={formatDateTime(summary.observed_at)}
              >
                Updated {formatRelativeTime(summary.observed_at)}
              </span>
            )}
            {summary?.freshness === "degraded" && (
              <Badge variant="warning" className="text-[0.65rem]">
                Status degraded
              </Badge>
            )}
            {summaryError && (
              <Badge variant="warning" className="text-[0.65rem]">
                Stale
              </Badge>
            )}
          </div>
        }
        title={bin.name}
        subtitle={
          bin.description ||
          "See who is watching, check time allowances, and grant extra minutes or pause in two taps."
        }
        actions={
          <div className="flex flex-wrap items-center gap-2">
            {canStartGroupWatchPass && (
              <Button
                type="button"
                size="sm"
                variant="secondary"
                onClick={() => setMovieNightOpen(true)}
              >
                <Clapperboard className="h-3.5 w-3.5" />
                {terms.group_watch_pass}
              </Button>
            )}
            {canControlStreams && (
              <Button type="button" size="sm" variant="outline" onClick={openBroadcastDialog}>
                <Megaphone className="h-3.5 w-3.5" />
                {terms.broadcast}
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={refreshing || summaryLoading}
              onClick={() => void onRefresh()}
            >
              <RefreshCw
                className={cn("h-3.5 w-3.5", (refreshing || summaryLoading) && "animate-spin")}
              />
              Refresh
            </Button>
          </div>
        }
      />

      {/* HH-18: Informational Maintenance Notices & Degraded Controls Banner */}
      <ServiceStatusBanner status={summary?.service_status} />

      {/* HH-09: Active Watch Pass Card */}
      {activeMovieNights.length > 0 && (
        <section aria-label="Active Watch Pass" className="space-y-3">
          {activeMovieNights.map((mvn) => (
            <Card key={mvn.id} className="border-primary/35 bg-primary/[0.04]">
              <CardContent className="flex flex-col gap-3 p-4 sm:flex-row sm:items-center sm:justify-between">
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="info" className="gap-1">
                      <Clapperboard className="h-3 w-3" />
                      Active {terms.group_watch_pass}
                    </Badge>
                    <span className="text-foreground text-sm font-bold">{mvn.media_title}</span>
                    {mvn.content_rating && (
                      <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                        {mvn.content_rating}
                      </Badge>
                    )}
                    {mvn.unlock_title && (
                      <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                        Title unlocked
                      </Badge>
                    )}
                  </div>
                  <p className="text-muted-foreground text-xs">
                    Watching:{" "}
                    <strong className="text-foreground">
                      {(mvn.recipients ?? [])
                        .map((r) => r.display_name || r.profile_name || r.username)
                        .join(", ")}
                    </strong>{" "}
                    · Ends automatically {formatDateTime(mvn.ends_at)} · Started by{" "}
                    {mvn.created_by_username}
                  </p>
                </div>
                {canControlStreams && (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={endingMovieNightId === mvn.id}
                    onClick={() => void handleEndMovieNight(mvn)}
                    className="shrink-0"
                  >
                    {endingMovieNightId === mvn.id ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Square className="h-3.5 w-3.5" />
                    )}
                    End {terms.group_watch_pass}
                  </Button>
                )}
              </CardContent>
            </Card>
          ))}
        </section>
      )}

      {/* 1. Needs Attention Strip (only shown when approvals, alerts, or refresh errors exist) */}
      {showNeedsAttention && (
        <section aria-label="Needs attention" className="space-y-3">
          {summaryError && (
            <div
              role="status"
              className="border-warning/40 bg-warning/10 flex flex-wrap items-center justify-between gap-2 rounded-xl border px-4 py-3 text-xs"
            >
              <div className="text-warning-label flex items-center gap-2 font-medium">
                <AlertTriangle className="h-4 w-4 shrink-0" />
                <span>Couldn&apos;t refresh live {terms.group_singular} status: {summaryError}</span>
              </div>
              <Button size="sm" variant="outline" onClick={() => void onRefresh()}>
                Try again
              </Button>
            </div>
          )}

          {pendingActionCount > 0 && (
            <div
              role="region"
              aria-label="Pending approvals"
              className="border-primary/30 bg-primary/6 rounded-2xl border p-4 space-y-3"
            >
              <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                <div className="flex items-center gap-2.5">
                  <div className="bg-primary/15 text-primary flex h-8 w-8 shrink-0 items-center justify-center rounded-xl">
                    <Inbox className="h-4 w-4" />
                  </div>
                  <div>
                    <div className="text-sm font-semibold">
                      {pendingActionCount} approval{pendingActionCount === 1 ? "" : "s"} waiting
                    </div>
                    <p className="text-muted-foreground text-xs">
                      {pendingAsksCount > 0
                        ? `${pendingAsksCount} time or pass ask${pendingAsksCount === 1 ? "" : "s"}`
                        : ""}
                      {pendingAsksCount > 0 && pendingRequestsCount > 0 ? " · " : ""}
                      {pendingRequestsCount > 0
                        ? `${pendingRequestsCount} media request${pendingRequestsCount === 1 ? "" : "s"}`
                        : ""}
                    </p>
                  </div>
                </div>
                {onOpenRequests && (
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    className="shrink-0"
                    onClick={onOpenRequests}
                  >
                    Open {terms.approval_inbox}
                    <ArrowRight className="h-3.5 w-3.5" />
                  </Button>
                )}
              </div>

              {/* Inline 1-tap approval queue for pending Member Asks */}
              {pendingAsks.length > 0 && (
                <div className="space-y-2">
                  {pendingAsks.slice(0, 3).map((ask) => {
                    const who = ask.profile_name || ask.username;
                    const busy = resolvingAskId === ask.id;
                    const askLabel =
                      ask.kind === "extra_time"
                        ? `+${ask.requested_minutes || 30} min extra time`
                        : ask.kind === "reward_request"
                          ? `${terms.reward} request: ${ask.reward_preset_label || ask.requested_note || ask.note || "Completed task"}`
                          : `${terms.pass_singular}: ${ask.media_title || "Title"}`;
                    return (
                      <div
                        key={ask.id}
                        className="border-border/75 bg-card/90 flex flex-col gap-2 rounded-xl border px-3.5 py-2.5 sm:flex-row sm:items-center sm:justify-between"
                      >
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5 text-sm font-semibold">
                            <span>{who}</span>
                            <span className="text-muted-foreground font-normal">asked for</span>
                            <Badge variant="warning" className="text-[0.7rem]">
                              {askLabel}
                            </Badge>
                          </div>
                          {ask.note && (
                            <p className="text-muted-foreground mt-0.5 truncate text-xs">
                              &ldquo;{ask.note}&rdquo;
                            </p>
                          )}
                        </div>
                        {!isReadOnly && (
                          <div className="flex shrink-0 items-center gap-1.5">
                            <Button
                              type="button"
                              size="sm"
                              disabled={busy || resolvingAskId !== null}
                              aria-label={`Approve ${askLabel} for ${who}`}
                              onClick={() => void handleQuickApproveAsk(ask)}
                            >
                              {busy ? (
                                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                              ) : (
                                <Check className="h-3.5 w-3.5" />
                              )}
                              Approve
                            </Button>
                            <Button
                              type="button"
                              size="sm"
                              variant="outline"
                              disabled={busy || resolvingAskId !== null}
                              aria-label={`Decline ${askLabel} for ${who}`}
                              onClick={() => void handleQuickDeclineAsk(ask)}
                            >
                              <X className="h-3.5 w-3.5" />
                              Decline
                            </Button>
                          </div>
                        )}
                      </div>
                    );
                  })}
                  {pendingAsks.length > 3 && onOpenRequests && (
                    <button
                      type="button"
                      onClick={onOpenRequests}
                      className="text-primary hover:underline text-xs font-medium"
                    >
                      +{pendingAsks.length - 3} more ask{pendingAsks.length - 3 === 1 ? "" : "s"} in
                      Requests
                    </button>
                  )}
                </div>
              )}

              {pendingMediaReqs.length > 0 && pendingAsks.length === 0 && (
                <div className="flex flex-wrap items-center gap-1.5 text-xs">
                  {pendingMediaReqs.slice(0, 3).map((req) => (
                    <Badge key={req.id} variant="outline" className="bg-card/80 font-normal">
                      {req.username}: <strong className="ms-1 font-semibold">{req.title}</strong>
                    </Badge>
                  ))}
                  {pendingMediaReqs.length > 3 && (
                    <span className="text-muted-foreground">
                      +{pendingMediaReqs.length - 3} more
                    </span>
                  )}
                </div>
              )}
            </div>
          )}

          {alerts.map((alert) => (
            <div
              key={alert.id}
              role="status"
              className={cn(
                "flex flex-col gap-2 rounded-xl border px-4 py-3 text-xs sm:flex-row sm:items-center sm:justify-between",
                alert.severity === "error"
                  ? "border-destructive/35 bg-destructive/10 text-destructive-label"
                  : "border-warning/35 bg-warning/10 text-warning-label",
              )}
            >
              <div className="flex items-start gap-2.5">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                <div>
                  <div className="font-semibold">{alert.title}</div>
                  <p className="text-muted-foreground mt-0.5">{alert.detail}</p>
                </div>
              </div>
              {alert.action && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  className="shrink-0"
                  onClick={() => handleAlertAction(alert)}
                >
                  Inspect
                  <ArrowRight className="h-3.5 w-3.5" />
                </Button>
              )}
            </div>
          ))}
        </section>
      )}

      {/* 2. Members & Profiles (Primary Daily Focus) */}
      <section aria-labelledby="household-people-heading" className="space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2
              id="household-people-heading"
              className="text-foreground flex items-center gap-2 text-base font-bold tracking-tight"
            >
              <Users className="text-primary h-4 w-4" />
              Members &amp; Profiles
              {people.length > 0 && (
                <Badge variant="secondary" className="tabular-nums">
                  {people.length}
                </Badge>
              )}
            </h2>
            <p className="text-muted-foreground text-xs">
              {activeWatchingCount > 0
                ? `${activeWatchingCount} watching right now · Actions apply only to the selected profile.`
                : "No one is watching right now · Actions apply only to the selected profile."}
            </p>
          </div>
          {onOpenTimeControls && (
            <Button type="button" size="sm" variant="ghost" onClick={onOpenTimeControls}>
              <Clock className="h-3.5 w-3.5" />
              {terms.schedules}
            </Button>
          )}
        </div>

        {summaryLoading && people.length === 0 ? (
          <div className="grid gap-4 md:grid-cols-2">
            {[0, 1].map((idx) => (
              <div
                key={idx}
                className="border-border/70 bg-card/60 h-44 animate-pulse rounded-2xl border p-4"
              />
            ))}
          </div>
        ) : people.length === 0 ? (
          <Card>
            <CardContent className="pt-6">
              <EmptyPanel
                icon={Users}
                title={`No ${terms.group_singular} members yet`}
                description="Add members or send an invite under Members to see their live status and daily viewing controls here."
              />
            </CardContent>
          </Card>
        ) : (
          <div className="grid gap-4 md:grid-cols-2">
            {people.map((person) => {
              const watching = person.watching ?? [];
              const isWatching = watching.length > 0;
              const isPausedByPerson = person.active_freeze?.scope === "person";
              const isPausedByRule = person.active_freeze?.scope === "rule";
              const add15Key = `${person.target_key}:add:15`;
              const add30Key = `${person.target_key}:add:30`;
              const unpauseKey = `${person.target_key}:unpause`;
              const anyBusyOnCard =
                busyActionKey !== null && busyActionKey.startsWith(`${person.target_key}:`);
              const recentCaveat = cardCaveatByKey[person.target_key];
              const personFinishExc = activeFinishExceptions.find(
                (ex) =>
                  ex.user_id === person.user_id &&
                  (!ex.profile_id || ex.profile_id === person.profile_id),
              );
              const canOfferFinishEpisode =
                finishEpisodeSupported &&
                canControlStreams &&
                !personFinishExc &&
                watching.some(
                  (s) => s.state === "playing" && (s.remaining_seconds ?? 0) > 0 && Boolean(s.media_item_id),
                );

              return (
                <Card
                  key={person.target_key}
                  className={cn(
                    "flex flex-col justify-between transition-colors",
                    isWatching && "border-emerald-500/35",
                    person.active_freeze && "border-info/40",
                  )}
                >
                  <CardContent className="flex flex-1 flex-col gap-3.5 p-4 sm:p-5">
                    {/* Person identity row */}
                    <div className="flex items-start justify-between gap-3">
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-foreground truncate text-base font-bold tracking-tight">
                            {person.display_name}
                          </span>
                          {person.is_child && (
                            <Badge variant="secondary" className="gap-1 px-1.5 py-0 text-[0.65rem]">
                              <Shield className="h-3 w-3" />
                              Restricted
                            </Badge>
                          )}
                          {person.account_role === "helper" && person.is_primary_profile && (
                            <Badge variant="info" className="px-1.5 py-0 text-[0.65rem]">
                              {terms.helper_role}
                            </Badge>
                          )}
                          {person.account_role === "manager" && person.is_primary_profile && (
                            <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                              {terms.manager_role}
                            </Badge>
                          )}
                          {person.sub_bin_name && (
                            <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                              {person.sub_bin_name}
                            </Badge>
                          )}
                        </div>
                        <div className="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs">
                          {person.shared_account && (
                            <span>Shared login · {person.username}</span>
                          )}
                          {!person.shared_account &&
                            person.username.toLowerCase() !== person.display_name.toLowerCase() && (
                              <span>@{person.username}</span>
                            )}
                          {person.today_bonus_minutes !== 0 && (
                            <span className="text-primary font-medium tabular-nums">
                              {person.today_bonus_minutes > 0
                                ? `+${person.today_bonus_minutes}m bonus today`
                                : `${person.today_bonus_minutes}m adjusted today`}
                            </span>
                          )}
                        </div>
                      </div>

                      {canSessionsSummary && isWatching && (
                        <span className="live-badge shrink-0">
                          {watching.length === 1 ? "Watching" : `${watching.length} screens`}
                        </span>
                      )}
                    </div>

                    {/* Live playback summary */}
                    {canSessionsSummary &&
                      (isWatching ? (
                        <div className="border-emerald-500/20 bg-emerald-500/6 space-y-1.5 rounded-xl border px-3 py-2">
                          {watching.map((sess, sIdx) => (
                            <div
                              key={sess.session_id || `${person.target_key}-s-${sIdx}`}
                              className="flex flex-wrap items-center justify-between gap-1.5 text-xs"
                            >
                              <div className="flex min-w-0 items-center gap-2">
                                <span
                                  aria-hidden="true"
                                  className={cn(
                                    "h-2 w-2 shrink-0 rounded-full",
                                    sess.state === "paused" ? "bg-amber-400" : "bg-emerald-400",
                                  )}
                                />
                                <span className="text-foreground truncate font-semibold">
                                  {sess.title || "Playing media"}
                                </span>
                              </div>
                              <div className="text-muted-foreground flex shrink-0 items-center gap-1.5">
                                <Tv className="h-3 w-3 shrink-0" aria-hidden="true" />
                                <span className="max-w-[10rem] truncate">{sess.device_name}</span>
                                {sess.state === "paused" && (
                                  <Badge variant="secondary" className="px-1 py-0 text-[0.625rem]">
                                    Paused
                                  </Badge>
                                )}
                              </div>
                            </div>
                          ))}
                        </div>
                      ) : (
                        <div className="text-muted-foreground flex items-center gap-1.5 text-xs">
                          <span
                            aria-hidden="true"
                            className="bg-muted-foreground/35 h-1.5 w-1.5 rounded-full"
                          />
                          <span>Not watching right now</span>
                        </div>
                      ))}

                    {/* Shared HH-07 Effective Policy Status */}
                    {person.effective_policy && (
                      <EffectivePolicyCard policy={person.effective_policy} variant="compact" />
                    )}

                    {/* Explicit caveat notice after granting time during bedtime/pause */}
                    {recentCaveat && (
                      <div
                        role="status"
                        className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2 rounded-xl border px-3 py-2 text-xs"
                      >
                        <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                        <span>{recentCaveat}</span>
                      </div>
                    )}

                    {/* Active HH-03 Finish Current Item Exception */}
                    {personFinishExc && (
                      <div className="border-info/35 bg-info/10 flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3 py-2 text-xs">
                        <div className="text-info-label flex items-center gap-1.5">
                          <Film className="h-3.5 w-3.5 shrink-0" />
                          <span>
                            Finishing <strong>{personFinishExc.media_title || "current item"}</strong>{" "}
                            (max {formatDateTime(personFinishExc.max_end_at)})
                          </span>
                        </div>
                        {canControlStreams && (
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            disabled={revokingFinishId === personFinishExc.id}
                            onClick={() => void handleRevokeFinishException(personFinishExc)}
                          >
                            Revoke
                          </Button>
                        )}
                      </div>
                    )}

                    {/* 2-Tap Daily Actions */}
                    <div className="mt-auto flex flex-wrap items-center gap-2 pt-1">
                      {canOfferFinishEpisode && (
                        <Button
                          type="button"
                          size="sm"
                          variant="secondary"
                          disabled={finishingKey === person.target_key}
                          onClick={() => void handleGrantFinishEpisode(person)}
                        >
                          {finishingKey === person.target_key ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <Film className="h-3.5 w-3.5" />
                          )}
                          Finish Episode
                        </Button>
                      )}
                      {person.can_quick_grant_time && (
                        <>
                          <Button
                            type="button"
                            size="sm"
                            variant="secondary"
                            disabled={anyBusyOnCard}
                            aria-label={`Add 15 minutes for ${person.display_name}`}
                            onClick={() => void handleQuickAddTime(person, 15)}
                          >
                            {busyActionKey === add15Key ? (
                              <Loader2 className="h-3.5 w-3.5 animate-spin" />
                            ) : (
                              <Plus className="h-3.5 w-3.5" />
                            )}
                            15 min
                          </Button>
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={anyBusyOnCard}
                            aria-label={`Add 30 minutes for ${person.display_name}`}
                            onClick={() => void handleQuickAddTime(person, 30)}
                          >
                            {busyActionKey === add30Key ? (
                              <Loader2 className="h-3.5 w-3.5 animate-spin" />
                            ) : (
                              <Plus className="h-3.5 w-3.5" />
                            )}
                            30 min
                          </Button>
                        </>
                      )}

                      {canPersistentPause &&
                        person.can_quick_pause &&
                        (isPausedByPerson ? (
                          <Button
                            type="button"
                            size="sm"
                            variant="default"
                            disabled={anyBusyOnCard}
                            aria-label={`End pause for ${person.display_name}`}
                            onClick={() => void handleQuickUnpause(person)}
                          >
                            {busyActionKey === unpauseKey ? (
                              <Loader2 className="h-3.5 w-3.5 animate-spin" />
                            ) : (
                              <Play className="h-3.5 w-3.5" />
                            )}
                            End Pause
                          </Button>
                        ) : isPausedByRule ? (
                          onOpenTimeControls ? (
                            <Button
                              type="button"
                              size="sm"
                              variant="outline"
                              onClick={onOpenTimeControls}
                            >
                              <Snowflake className="h-3.5 w-3.5" />
                              Paused by rule
                            </Button>
                          ) : (
                            <span className="text-muted-foreground text-xs">
                              Paused by shared rule
                            </span>
                          )
                        ) : (
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={anyBusyOnCard}
                            aria-label={`Pause playback for ${person.display_name}`}
                            onClick={() => openPauseDialog(person)}
                          >
                            <Pause className="h-3.5 w-3.5" />
                            Pause
                          </Button>
                        ))}

                      {isReadOnly && (
                        <span className="text-muted-foreground text-[0.72rem]">
                          Switch to primary profile for quick actions
                        </span>
                      )}
                    </div>
                  </CardContent>
                </Card>
              );
            })}
          </div>
        )}
      </section>

      {/* 2.5 Operational Activity Feed (HH-17) */}
      <section aria-label={terms.activity_feed}>
        <HouseholdActivityCard
          binId={bin.id}
          compact
          onActionUndone={onRefresh}
          onViewAll={onOpenActivityFeed}
        />
      </section>

      {/* 3. Collapsible Capacity & Diagnostics Panel (Default Collapsed) */}
      <section aria-label="Capacity and diagnostics">
        <Card className="overflow-hidden">
          <button
            type="button"
            aria-expanded={diagnosticsOpen}
            aria-controls="household-diagnostics-panel"
            onClick={() => setDiagnosticsOpen((prev) => !prev)}
            className="hover:bg-accent/40 focus-visible:ring-ring flex w-full flex-wrap items-center justify-between gap-3 px-5 py-4 text-left transition-colors outline-none focus-visible:ring-2"
          >
            <div className="flex min-w-0 items-center gap-2.5">
              <Activity className="text-muted-foreground h-4 w-4 shrink-0" />
              <div className="min-w-0">
                <div className="text-foreground text-sm font-semibold">
                  {terms.capacity} &amp; Diagnostics
                </div>
                <div className="text-muted-foreground text-xs">
                  Stream allocations, transcodes, VIP priority, live session table, and recent log
                </div>
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="outline" className="tabular-nums text-[0.7rem]">
                {activeStreams} / {formatLimit(maxStreams)} streams
              </Badge>
              <Badge variant="outline" className="tabular-nums text-[0.7rem]">
                {activeTranscodes} / {formatLimit(maxTranscodes)} transcodes
              </Badge>
              <Badge variant="secondary" className="tabular-nums text-[0.7rem]">
                {members.length} / {formatLimit(bin.max_accounts)} accounts
              </Badge>
              {diagnosticsOpen ? (
                <ChevronUp className="text-muted-foreground h-4 w-4 shrink-0" />
              ) : (
                <ChevronDown className="text-muted-foreground h-4 w-4 shrink-0" />
              )}
            </div>
          </button>

          {diagnosticsOpen && (
            <div
              id="household-diagnostics-panel"
              className="border-border/70 space-y-6 border-t p-5"
            >
              {/* 4 KPI stat tiles */}
              <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
                <KpiCard
                  label="Active Streams"
                  value={
                    <span>
                      {activeStreams}
                      <span className="text-muted-foreground text-base font-normal">
                        {" "}
                        / {formatLimit(maxStreams)}
                      </span>
                    </span>
                  }
                  icon={Activity}
                  progress={maxStreams > 0 ? streamPct : 0}
                  indicatorClassName={streamPct >= 90 ? "bg-destructive" : undefined}
                  subtext={
                    <>
                      {overview.allocated_streams} allocated across {members.length} account
                      {members.length === 1 ? "" : "s"}
                      {overview.paused_streams > 0 ? ` · ${overview.paused_streams} paused` : ""}
                    </>
                  }
                />

                <KpiCard
                  label="Transcodes"
                  value={
                    <span>
                      {activeTranscodes}
                      <span className="text-muted-foreground text-base font-normal">
                        {" "}
                        / {formatLimit(maxTranscodes)}
                      </span>
                    </span>
                  }
                  icon={Cpu}
                  progress={maxTranscodes > 0 ? transcodePct : 0}
                  indicatorClassName={transcodePct >= 90 ? "bg-warning" : undefined}
                  subtext={
                    parent.transcode_allowed
                      ? `${overview.allocated_transcodes} transcode seats allocated`
                      : "Video transcoding disabled at group ceiling"
                  }
                />

                <KpiCard
                  label={`${terms.group_singular} Accounts`}
                  value={
                    <span>
                      {members.length}
                      <span className="text-muted-foreground text-base font-normal">
                        {" "}
                        / {formatLimit(bin.max_accounts)}
                      </span>
                    </span>
                  }
                  icon={Users}
                  progress={bin.max_accounts > 0 ? accountsPct : 0}
                  subtext={`${subGroups.length} ${subGroups.length === 1 ? terms.subgroup_singular : terms.subgroup_plural} · ${overview.pending_invites_count} pending invite${overview.pending_invites_count === 1 ? "" : "s"}`}
                />

                <KpiCard
                  label="Pending Action"
                  value={pendingActionCount}
                  icon={Inbox}
                  badge={
                    pendingActionCount > 0 ? (
                      <Badge variant="warning" className="tabular-nums">
                        Needs review
                      </Badge>
                    ) : undefined
                  }
                  subtext={
                    pendingActionCount > 0
                      ? `${pendingRequestsCount} media request${pendingRequestsCount === 1 ? "" : "s"} · ${pendingAsksCount} member ask${pendingAsksCount === 1 ? "" : "s"}`
                      : "All requests & asks caught up"
                  }
                />
              </div>

              {/* Live Streams Table */}
              {canSessionsSummary && (
                <Card>
                  <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                    <div>
                      <CardTitle className="flex items-center gap-2">
                        <Radio className="h-4 w-4 text-emerald-400" />
                        Live Streams
                      {liveSessions.length > 0 && (
                        <span className="live-badge ms-1">{liveSessions.length} active</span>
                      )}
                    </CardTitle>
                    <CardDescription>
                      Real-time playback with friendly device names, VIP eviction preview, and
                      direct stream controls.
                    </CardDescription>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="outline" className="tabular-nums">
                      <Shield className="h-3 w-3" />
                      Priority P{parent.stream_priority} ·{" "}
                      {formatEvictionPolicy(parent.group_eviction_policy)}
                    </Badge>
                    {onOpenDevices && (
                      <Button size="sm" variant="outline" onClick={onOpenDevices}>
                        <MonitorSmartphone className="h-3.5 w-3.5" />
                        Devices
                      </Button>
                    )}
                  </div>
                </CardHeader>
                <CardContent>
                  {liveSessions.length === 0 ? (
                    <EmptyPanel
                      icon={Play}
                      title="No active streams right now"
                      description="Active streams, transcode state, VIP priority, and direct controls will appear here while someone is watching."
                    />
                  ) : (
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>Member</TableHead>
                          <TableHead>Watching</TableHead>
                          <TableHead>Playback</TableHead>
                          <TableHead>Priority &amp; Eviction</TableHead>
                          <TableHead className="text-end">Controls</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {liveSessions.map((sess, idx) => {
                          const catMeta = deviceCategoryMeta(sess.device_category);
                          const CatIcon = catMeta?.icon;
                          const deviceDisplay = sess.device_nickname?.trim() || sess.client_name;
                          const showRawClient =
                            Boolean(sess.device_nickname?.trim()) &&
                            Boolean(sess.client_name?.trim());

                          return (
                            <TableRow key={sess.session_id || `${sess.user_id}-${idx}`}>
                              <TableCell>
                                <div className="font-semibold">
                                  {sess.username || `User #${sess.user_id}`}
                                </div>
                                <div className="text-muted-foreground text-xs">
                                  {sess.profile_name ? `${sess.profile_name} · ` : ""}
                                  {sess.sub_group_name || parent.name}
                                </div>
                              </TableCell>
                              <TableCell className="max-w-xs">
                                <div className="truncate font-medium" title={sess.display_title}>
                                  {sess.display_title || sess.media_title || "Playing media"}
                                </div>
                                <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs">
                                  {sess.media_type && (
                                    <span className="text-muted-foreground capitalize">
                                      {sess.media_type}
                                    </span>
                                  )}
                                  {sess.media_type && deviceDisplay && (
                                    <span className="text-muted-foreground">·</span>
                                  )}
                                  {deviceDisplay ? (
                                    <span
                                      className={
                                        sess.device_nickname?.trim()
                                          ? "text-foreground font-medium"
                                          : "text-muted-foreground"
                                      }
                                    >
                                      {deviceDisplay}
                                    </span>
                                  ) : !sess.media_type ? (
                                    <span className="text-muted-foreground">—</span>
                                  ) : null}
                                  {showRawClient && (
                                    <span className="text-muted-foreground text-[0.7rem]">
                                      ({sess.client_name})
                                    </span>
                                  )}
                                  {catMeta && CatIcon && (
                                    <Badge
                                      variant="outline"
                                      className="px-1.5 py-0 text-[0.625rem]"
                                    >
                                      <CatIcon className="h-2.5 w-2.5" />
                                      {catMeta.label}
                                    </Badge>
                                  )}
                                  {canRenameDevices && sess.device_key && (
                                    <button
                                      type="button"
                                      title={`Rename ${deviceDisplay || "device"}`}
                                      aria-label={`Rename ${deviceDisplay || "device"}`}
                                      onClick={() => {
                                        setRenameTarget(sess);
                                        setRenameValue(sess.device_nickname ?? "");
                                      }}
                                      className="text-muted-foreground hover:text-foreground hover:bg-accent inline-flex h-5 w-5 items-center justify-center rounded transition-colors"
                                    >
                                      <Pencil className="h-3 w-3" />
                                    </button>
                                  )}
                                </div>
                              </TableCell>
                              <TableCell>
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <Badge variant={sess.is_transcoding ? "warning" : "success"}>
                                    {sess.is_transcoding ? "Transcode" : "Direct"}
                                  </Badge>
                                  {sess.is_paused && (
                                    <Badge variant="secondary">
                                      <Pause className="h-3 w-3" />
                                      Paused
                                    </Badge>
                                  )}
                                </div>
                                <div className="text-muted-foreground mt-1 text-xs tabular-nums">
                                  {formatRemaining(sess.remaining_seconds)}
                                </div>
                              </TableCell>
                              <TableCell>
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <Badge variant="outline" className="tabular-nums">
                                    VIP P{sess.effective_priority}
                                  </Badge>
                                  {sess.is_next_eviction_victim && (
                                    <Badge variant="warning">
                                      <AlertTriangle className="h-3 w-3" />
                                      Next eviction victim
                                    </Badge>
                                  )}
                                </div>
                              </TableCell>
                              <TableCell className="text-end whitespace-nowrap">
                                {canControlStreams && sess.controllable && sess.session_id ? (
                                  <div className="flex items-center justify-end gap-1.5">
                                    <Button
                                      size="sm"
                                      variant="outline"
                                      onClick={() => {
                                        setMsgTarget(sess);
                                        setMsgText("");
                                      }}
                                    >
                                      <MessageSquare className="h-3.5 w-3.5" />
                                      Message
                                    </Button>
                                    <Button
                                      size="sm"
                                      variant="destructive"
                                      onClick={() => {
                                        setStopTarget(sess);
                                        setStopReason("");
                                      }}
                                    >
                                      <Square className="h-3.5 w-3.5" />
                                      Stop
                                    </Button>
                                  </div>
                                ) : (
                                  <span className="text-muted-foreground text-xs">
                                    {isReadOnly
                                      ? "Read-only"
                                      : !canControlStreams
                                        ? "Disabled"
                                        : "Summary only"}
                                  </span>
                                )}
                              </TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  )}
                </CardContent>
              </Card>
              )}

              {/* Recent Activity */}
              <Card>
                <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                  <div>
                    <CardTitle className="flex items-center gap-2">
                      <FileClock className="text-muted-foreground h-4 w-4" />
                      Recent Activity
                    </CardTitle>
                    <CardDescription>
                      Latest actions taken inside this Bin by managers, helpers, and admins.
                    </CardDescription>
                  </div>
                  {recentKilledCount > 0 && onInspectKilledStreams && (
                    <Button
                      size="sm"
                      variant="outline"
                      className="border-destructive/30 text-destructive-label hover:bg-destructive/10 shrink-0"
                      onClick={onInspectKilledStreams}
                    >
                      <Square className="h-3 w-3" />
                      {recentKilledCount} Killed Stream{recentKilledCount === 1 ? "" : "s"} ·
                      Inspect Log
                    </Button>
                  )}
                </CardHeader>
                <CardContent>
                  {recentAudit.length === 0 ? (
                    <EmptyPanel
                      icon={FileClock}
                      title="No activity recorded yet"
                      description="Quick actions, member updates, collection mirrors, and stream actions will appear here."
                    />
                  ) : (
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>When</TableHead>
                          <TableHead>Actor</TableHead>
                          <TableHead>Action</TableHead>
                          <TableHead>Target</TableHead>
                          <TableHead>Detail</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {recentAudit.slice(0, 15).map((entry) => (
                          <TableRow key={entry.id}>
                            <TableCell
                              className="text-muted-foreground whitespace-nowrap text-xs tabular-nums"
                              title={formatDateTime(entry.timestamp)}
                            >
                              {formatRelativeTime(entry.timestamp)}
                            </TableCell>
                            <TableCell className="font-medium">
                              {entry.actor_username || "system"}
                            </TableCell>
                            <TableCell>
                              <Badge variant="secondary" className="font-mono text-[0.7rem]">
                                {entry.action}
                              </Badge>
                            </TableCell>
                            <TableCell className="font-medium">{entry.target || "—"}</TableCell>
                            <TableCell className="text-muted-foreground max-w-md text-xs">
                              {formatAuditDetail(entry.detail)}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  )}
                </CardContent>
              </Card>
            </div>
          )}
        </Card>
      </section>

      {/* Pause Person Dialog (Profile-Scoped — Never closes on outside click or Escape) */}
      <Dialog
        open={canPersistentPause && pauseTarget !== null}
        onOpenChange={(open) => {
          if (!open && !pauseBusy) {
            setPauseTarget(null);
            setPauseNote("");
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Pause className="text-primary h-4.5 w-4.5 shrink-0" />
              Pause {pauseTarget?.display_name}
            </DialogTitle>
            <DialogDescription>
              {pauseTarget?.shared_account
                ? `Affects ${pauseTarget.display_name} only — other profiles on ${pauseTarget.username}'s login and other Bin members stay unchanged.`
                : `Affects ${pauseTarget?.display_name} only — other Bin members stay unchanged.`}
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleConfirmPause} className="flex flex-col gap-4">
            <div className="flex flex-col gap-2">
              <Label>Pause duration</Label>
              <div className="grid gap-2 sm:grid-cols-2" role="radiogroup" aria-label="Pause duration">
                {pausePresets.map((preset) => {
                  const selected = preset.id === selectedPausePreset.id;
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      role="radio"
                      aria-checked={selected}
                      onClick={() => setPausePresetId(preset.id)}
                      className={cn(
                        "focus-visible:ring-ring flex flex-col items-start rounded-xl border px-3 py-2.5 text-left transition-colors outline-none focus-visible:ring-2",
                        selected
                          ? "border-primary bg-primary/12 text-foreground"
                          : "border-border bg-surface/50 text-foreground/85 hover:bg-accent/60",
                        preset.id === "indefinite" && "sm:col-span-2",
                      )}
                    >
                      <span className="text-xs font-semibold">{preset.label}</span>
                      <span className="text-muted-foreground text-[0.7rem]">{preset.sublabel}</span>
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="pause-person-note">Note (optional)</Label>
              <Input
                id="pause-person-note"
                value={pauseNote}
                maxLength={120}
                onChange={(e) => setPauseNote(e.target.value)}
                placeholder="e.g. Break time or Maintenance"
              />
            </div>

            <DialogFooter className="flex-wrap gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={pauseBusy}
                onClick={() => {
                  setPauseTarget(null);
                  setPauseNote("");
                }}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={!canPersistentPause || pauseBusy}>
                {pauseBusy ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Pause className="h-4 w-4" />
                )}
                {pauseBusy ? "Pausing..." : `Pause ${pauseTarget?.display_name}`}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Broadcast to Active Streams Dialog */}
      <Dialog open={broadcastOpen} onOpenChange={setBroadcastOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Megaphone className="text-primary h-5 w-5 shrink-0" />
              {terms.broadcast} to Active Streams
            </DialogTitle>
            <DialogDescription>
              Send an on-screen toast notification to all currently playing streams in{" "}
              <strong>{bin.name}</strong> or a specific {terms.subgroup_singular}.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleSendBroadcast} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between gap-2">
                <Label htmlFor="broadcast-target">Target Audience</Label>
                <Badge
                  variant={selectedBroadcastStreamCount > 0 ? "success" : "outline"}
                  className="tabular-nums"
                >
                  {selectedBroadcastStreamCount} active stream
                  {selectedBroadcastStreamCount === 1 ? "" : "s"}
                </Badge>
              </div>
              <Select value={broadcastTargetGroup} onValueChange={setBroadcastTargetGroup}>
                <SelectTrigger id="broadcast-target">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="0">
                    All Active {terms.group_singular} Streams ({countMatchingStreams("0")} active)
                  </SelectItem>
                  {subGroups.map((sg) => (
                    <SelectItem key={sg.id} value={sg.id}>
                      {sg.name} ({countMatchingStreams(sg.id)} active)
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div className="flex flex-col gap-2">
              <Label className="text-muted-foreground text-xs">Quick Presets</Label>
              <div className="flex flex-wrap gap-1.5">
                {BROADCAST_PRESETS.map((preset) => (
                  <button
                    key={preset}
                    type="button"
                    onClick={() => setBroadcastMsg(preset)}
                    className="border-border bg-secondary/60 text-muted-foreground hover:text-foreground hover:bg-secondary rounded-md border px-2.5 py-1 text-xs transition-colors"
                  >
                    {preset}
                  </button>
                ))}
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between gap-2">
                <Label htmlFor="broadcast-message">Message</Label>
                <span className="text-muted-foreground text-xs tabular-nums">
                  {broadcastMsg.length} / 300
                </span>
              </div>
              <Textarea
                id="broadcast-message"
                value={broadcastMsg}
                onChange={(e) => setBroadcastMsg(e.target.value.slice(0, 300))}
                maxLength={300}
                placeholder="Type an on-screen announcement for active players..."
                rows={3}
                required
              />
            </div>

            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setBroadcastOpen(false)}>
                Cancel
              </Button>
              <Button type="submit" disabled={broadcastBusy || !broadcastMsg.trim()}>
                <Send className="h-4 w-4" />
                {broadcastBusy ? "Sending..." : `Send ${terms.broadcast}`}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Message Session Dialog */}
      <Dialog open={msgTarget !== null} onOpenChange={(open) => !open && setMsgTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Message {msgTarget?.username}</DialogTitle>
            <DialogDescription>
              Send an on-screen toast message to{" "}
              <strong>{msgTarget?.display_title || "this playback session"}</strong>.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleSendMessage} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="session-msg">Message</Label>
              <Textarea
                id="session-msg"
                value={msgText}
                onChange={(e) => setMsgText(e.target.value)}
                placeholder="e.g. Hey! We're almost at the stream cap — mind pausing if you're not watching?"
                rows={3}
                required
              />
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setMsgTarget(null)}>
                Cancel
              </Button>
              <Button type="submit" disabled={msgBusy}>
                {msgBusy ? "Sending..." : "Send Message"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Rename Live Session Device Dialog */}
      <Dialog
        open={renameTarget !== null}
        onOpenChange={(open) => {
          if (!open && !renameBusy) {
            setRenameTarget(null);
            setRenameValue("");
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Pencil className="text-primary h-4 w-4 shrink-0" />
              Rename Device
            </DialogTitle>
            <DialogDescription>
              Give{" "}
              <strong>
                {renameTarget?.client_name || renameTarget?.device_platform || "this device"}
              </strong>{" "}
              ({renameTarget?.username}) a friendly name. Leave blank to clear the nickname.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleRenameDevice} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="live-device-nickname">Friendly Nickname</Label>
              <div className="flex items-center gap-2">
                <Input
                  id="live-device-nickname"
                  value={renameValue}
                  maxLength={64}
                  onChange={(e) => setRenameValue(e.target.value)}
                  placeholder="e.g. Alex's iPad or Office Apple TV"
                  autoFocus
                />
                {renameValue && (
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => setRenameValue("")}
                  >
                    Clear
                  </Button>
                )}
              </div>
            </div>
            <DialogFooter className="flex-wrap gap-2">
              <Button
                type="button"
                variant="outline"
                disabled={renameBusy}
                onClick={() => {
                  setRenameTarget(null);
                  setRenameValue("");
                }}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={renameBusy}>
                {renameBusy ? "Saving..." : "Save Name"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Stop Session Dialog */}
      <Dialog open={stopTarget !== null} onOpenChange={(open) => !open && setStopTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Stop stream for {stopTarget?.username}?</DialogTitle>
            <DialogDescription>
              This immediately terminates{" "}
              <strong>{stopTarget?.display_title || "the active stream"}</strong> and displays your
              optional reason on their player.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleStopSession} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="stop-reason">Reason (optional)</Label>
              <Input
                id="stop-reason"
                value={stopReason}
                onChange={(e) => setStopReason(e.target.value)}
                placeholder="e.g. Freeing up a Bin stream slot"
              />
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setStopTarget(null)}>
                Cancel
              </Button>
              <Button type="submit" variant="destructive" disabled={stopBusy}>
                {stopBusy ? "Stopping..." : "Stop Stream"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {/* HH-09 Movie Night Dialog */}
      <MovieNightDialog
        open={movieNightOpen}
        onOpenChange={setMovieNightOpen}
        binId={bin.id}
        onStarted={onRefresh}
      />
    </div>
  );
}
