import {
  AlertTriangle,
  Bell,
  Boxes,
  CalendarDays,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Gift,
  Globe,
  Hourglass,
  Layers,
  LayoutList,
  MinusCircle,
  Monitor,
  Moon,
  OctagonX,
  Pencil,
  PiggyBank,
  Play,
  Plus,
  PlusCircle,
  RefreshCw,
  RotateCcw,
  Save,
  ScrollText,
  ShieldCheck,
  SlidersHorizontal,
  Smartphone,
  Snowflake,
  Sparkles,
  Timer,
  Trash2,
  Tv,
  User,
  Users,
  X,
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
import { Card, CardContent } from "@/components/ui/card";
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
import { Progress } from "@/components/ui/progress";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { SegmentedTabs, type SegmentedTabItem } from "@/components/ui/segmented-tabs";
import { Switch } from "@/components/ui/switch";
import {
  formatDateTime,
  formatFrozenUntil,
  formatMinutes,
  formatRelativeTime,
  formatScheduleWindow,
  formatShortDate,
  pct,
  todayDateInTimezone,
} from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { GENERIC_TERMS, useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import { RoutineExceptionDialog } from "@/surfaces/bin/RoutineExceptionDialog";
import { SimpleRoutineDialog } from "@/surfaces/bin/SimpleRoutineDialog";
import { TimeControlsCalendarView } from "@/surfaces/bin/TimeControlsCalendarView";
import { TimeRuleDialog } from "@/surfaces/bin/TimeRuleDialog";
import { TimeRuleLogDialog } from "@/surfaces/bin/TimeRuleLogDialog";
import type {
  AccessGroup,
  FamilyRoutine,
  MemberScreenTimeBankView,
  BinMemberView,
  BinOverview,
  BinTimeBankView,
  BinTimeControlsView,
  RoutineExceptionView,
  ScheduleWindow,
  ScreenTimeBankConfig,
  ScreenTimeBankTxKind,
  TerminologyTerms,
  TimeRuleInput,
  TimeRuleStatus,
} from "@/types";

interface BinTimeControlsTabProps {
  overview: BinOverview;
  onRefreshOverview?: () => Promise<void> | void;
}

const FREEZE_PRESETS = [
  { durationMinutes: 60, label: "1 Hour", sublabel: "Quick break" },
  { durationMinutes: 720, label: "Until Tomorrow (12h)", sublabel: "Rest of tonight" },
  { durationMinutes: -1, label: "Until Unpaused", sublabel: "Manual resume" },
] as const;

const ADJUST_PRESETS = [
  { minutes: 15, label: "15m" },
  { minutes: 30, label: "30m" },
  { minutes: 60, label: "1h" },
  { minutes: 120, label: "2h" },
  { minutes: 180, label: "3h" },
] as const;

const REWARD_BANK_PRESETS = [
  { minutes: 15, label: "+15m" },
  { minutes: 30, label: "+30m" },
  { minutes: 60, label: "+60m" },
  { minutes: -15, label: "-15m" },
  { minutes: -30, label: "-30m" },
] as const;

const MAX_REWARD_NOTE_PRESETS = 20;
const MAX_REWARD_NOTE_PRESET_LENGTH = 80;
const MAX_SUGGESTION_CHIPS = 8;

const DEFAULT_TIME_BANK_CONFIG: ScreenTimeBankConfig = {
  enabled: false,
  rollover_enabled: true,
  max_rollover_per_day_minutes: 30,
  max_bank_balance_minutes: 180,
  redeem_step_minutes: 15,
  reward_note_presets: [],
};

function normalizeRewardNotePresets(list: ReadonlyArray<string> | undefined | null): string[] {
  if (!list || list.length === 0) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of list) {
    let trimmed = raw.trim();
    if (!trimmed) continue;
    if (trimmed.length > MAX_REWARD_NOTE_PRESET_LENGTH) {
      trimmed = trimmed.slice(0, MAX_REWARD_NOTE_PRESET_LENGTH).trim();
      if (!trimmed) continue;
    }
    const key = trimmed.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(trimmed);
    if (out.length >= MAX_REWARD_NOTE_PRESETS) break;
  }
  return out;
}

function formatDeviceCategoryLabel(cat: string): string {
  switch (cat) {
    case "mobile_tablet":
      return "Phones & Tablets";
    case "tv_living_room":
      return "TVs & Consoles";
    case "web":
      return "Web Browsers";
    case "desktop":
      return "Desktop Apps";
    default:
      return cat;
  }
}

function getRuleDeviceFilterBadges(rule: TimeRuleStatus): {
  primaryLabel: string;
  extraPatterns: string[];
  overflowCount: number;
  mode: "include" | "exclude";
  icon: typeof Smartphone;
  tooltip: string;
} | null {
  const mode = rule.device_filter_mode;
  if (mode !== "include" && mode !== "exclude") return null;
  const cats = rule.device_categories ?? [];
  const patterns = (rule.device_patterns ?? []).filter((p) => p.trim().length > 0);
  if (cats.length === 0 && patterns.length === 0) return null;

  const icon =
    cats.length === 1 && cats[0] === "tv_living_room"
      ? Tv
      : cats.length === 1 && cats[0] === "web"
        ? Globe
        : cats.length === 1 && cats[0] === "desktop"
          ? Monitor
          : Smartphone;

  const catLabels = cats.map(formatDeviceCategoryLabel);
  const fullParts = [...catLabels, ...patterns.map((p) => `"${p}"`)];
  const tooltip =
    mode === "include"
      ? `Only applies to: ${fullParts.join(", ")}`
      : `Applies to all devices except: ${fullParts.join(", ")}`;

  let primaryLabel: string;
  let extraPatterns: string[] = [];
  let overflowCount = 0;

  if (catLabels.length > 0) {
    primaryLabel =
      mode === "include"
        ? `${catLabels.join(", ")} only`
        : `Excludes ${catLabels.join(", ")}`;
    extraPatterns = patterns.slice(0, 2);
    overflowCount = Math.max(0, patterns.length - 2);
  } else {
    primaryLabel =
      mode === "include" ? `Only "${patterns[0]}"` : `Excludes "${patterns[0]}"`;
    extraPatterns = patterns.slice(1, 2);
    overflowCount = Math.max(0, patterns.length - 2);
  }

  return {
    primaryLabel,
    extraPatterns,
    overflowCount,
    mode,
    icon,
    tooltip,
  };
}

function bankTxMeta(kind: ScreenTimeBankTxKind, minutes: number, rewardLabel: string) {
  switch (kind) {
    case "deposit":
      return {
        variant: "success" as const,
        label: `+${formatMinutes(Math.abs(minutes))} ${rewardLabel}`,
      };
    case "deduct":
      return {
        variant: "dangerSoft" as const,
        label: `-${formatMinutes(Math.abs(minutes))} Deducted`,
      };
    case "rollover":
      return {
        variant: "info" as const,
        label: `+${formatMinutes(Math.abs(minutes))} Rollover`,
      };
    case "redeem":
      return {
        variant: "secondary" as const,
        label: `-${formatMinutes(Math.abs(minutes))} Redeemed`,
      };
    default:
      return {
        variant: "outline" as const,
        label: `${minutes >= 0 ? "+" : "-"}${formatMinutes(Math.abs(minutes))}`,
      };
  }
}

function stripScopePrefix(label: string, prefix: string): string {
  const lower = label.toLowerCase();
  const pLower = prefix.toLowerCase();
  if (lower.startsWith(pLower)) {
    return label.slice(prefix.length).trim();
  }
  return label;
}

function resolveScopeMeta(
  rule: TimeRuleStatus,
  subGroups: AccessGroup[],
  members: BinMemberView[],
  terms: TerminologyTerms,
) {
  switch (rule.scope_kind) {
    case "sub_group": {
      const matched = subGroups.find((g) => Number(g.id) === rule.target_group_id);
      const raw = rule.target_label
        ? stripScopePrefix(
            stripScopePrefix(rule.target_label, `${terms.subgroup_singular}:`),
            `${GENERIC_TERMS.subgroup_singular}:`,
          )
        : matched?.name || (rule.target_group_id ? `#${rule.target_group_id}` : "Selected");
      return { icon: Layers, label: `${terms.subgroup_singular}: ${raw}` };
    }
    case "user": {
      const matched = members.find((m) => Number(m.id) === rule.target_user_id);
      const raw = rule.target_label
        ? stripScopePrefix(rule.target_label, "Member:")
        : matched?.username || (rule.target_user_id ? `#${rule.target_user_id}` : "Selected");
      return { icon: User, label: `Member: ${raw}` };
    }
    case "profile": {
      const raw = rule.target_label
        ? stripScopePrefix(rule.target_label, "Profile:")
        : rule.target_profile_id || "Selected";
      return { icon: Users, label: `Profile: ${raw}` };
    }
    case "bin":
    default:
      return { icon: Boxes, label: `Entire ${terms.group_singular}` };
  }
}

function ruleStatusBadge(rule: TimeRuleStatus, scheduleClosedLabel: string) {
  if (!rule.enabled) {
    return { variant: "secondary" as const, icon: Clock, label: "Disabled" };
  }
  if (rule.is_frozen || rule.status === "frozen") {
    return { variant: "info" as const, icon: Snowflake, label: "Frozen" };
  }
  switch (rule.status) {
    case "warning":
      return { variant: "warning" as const, icon: AlertTriangle, label: "Warning" };
    case "blocked_schedule":
      return { variant: "dangerSoft" as const, icon: Moon, label: scheduleClosedLabel };
    case "blocked_quota":
      return { variant: "dangerSoft" as const, icon: Hourglass, label: "Limit Reached" };
    case "ok":
    default:
      return { variant: "success" as const, icon: CheckCircle2, label: "Active" };
  }
}

function toRuleInput(rule: TimeRuleStatus, enabledOverride?: boolean): TimeRuleInput {
  return {
    name: rule.name,
    enabled: enabledOverride ?? rule.enabled,
    timezone: rule.timezone,
    scope_kind: rule.scope_kind,
    enforcement_mode: rule.enforcement_mode || "stop_all",
    device_filter_mode: rule.device_filter_mode || "any",
    device_categories: rule.device_categories ?? [],
    device_patterns: rule.device_patterns ?? [],
    ...(rule.target_group_id !== undefined ? { target_group_id: rule.target_group_id } : {}),
    ...(rule.target_user_id !== undefined ? { target_user_id: rule.target_user_id } : {}),
    ...(rule.target_profile_id !== undefined ? { target_profile_id: rule.target_profile_id } : {}),
    ...(rule.target_label !== undefined ? { target_label: rule.target_label } : {}),
    allowed_windows: rule.allowed_windows ?? [],
    daily_limit_minutes: rule.daily_limit_minutes ?? 0,
    weekend_limit_minutes: rule.weekend_limit_minutes ?? 0,
    weekly_limit_minutes: rule.weekly_limit_minutes ?? 0,
    warn_milestones_minutes: rule.warn_milestones_minutes ?? [],
    finish_episode_grace_minutes: rule.finish_episode_grace_minutes ?? 0,
  };
}

export function BinTimeControlsTab({ overview, onRefreshOverview }: BinTimeControlsTabProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canSessionsControl = hasCap("sessions_control");
  const canSeeSessions = hasCap("sessions_summary") || hasCap("monitor_read");
  const canEnforce = canSessionsControl && canSeeSessions;
  const { bin } = overview;
  const subGroups = useMemo(() => overview.sub_groups ?? [], [overview.sub_groups]);
  const members = useMemo(() => overview.members ?? [], [overview.members]);
  const isHelper = overview.viewer_role === "helper";
  const canEditRules = !isHelper && !overview.read_only_profile && canEnforce;
  const canOperateDayToDay = !overview.read_only_profile && canEnforce;

  const [view, setView] = useState<BinTimeControlsView | null>(null);
  const [routines, setRoutines] = useState<FamilyRoutine[]>([]);
  const [routineExceptions, setRoutineExceptions] = useState<RoutineExceptionView[]>([]);
  const [routineExceptionDialogOpen, setRoutineExceptionDialogOpen] = useState(false);
  const [cancellingExceptionId, setCancellingExceptionId] = useState<string | null>(null);
  const [routineDialogOpen, setRoutineDialogOpen] = useState(false);
  const [editingRoutine, setEditingRoutine] = useState<FamilyRoutine | null>(null);
  const [deletingRoutine, setDeletingRoutine] = useState<FamilyRoutine | null>(null);
  const [deleteRoutineBusy, setDeleteRoutineBusy] = useState(false);
  const [busyRoutineId, setBusyRoutineId] = useState<string | null>(null);
  const [timeBank, setTimeBank] = useState<BinTimeBankView | null>(null);
  const [timeBankError, setTimeBankError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const requestIdRef = useRef(0);

  // Action states
  const [enforcing, setEnforcing] = useState(false);
  const [busyRuleId, setBusyRuleId] = useState<string | null>(null);

  // View switcher: Rules vs Outlook-style Week Calendar vs Time Reserve / Bank
  const [viewMode, setViewMode] = useState<"list" | "calendar" | "bank">("list");

  // Time reserve config form state (only hydrated when not dirty so background polling never wipes edits)
  const [bankEnabled, setBankEnabled] = useState(DEFAULT_TIME_BANK_CONFIG.enabled);
  const [bankRolloverEnabled, setBankRolloverEnabled] = useState(
    DEFAULT_TIME_BANK_CONFIG.rollover_enabled,
  );
  const [bankMaxRollover, setBankMaxRollover] = useState(
    String(DEFAULT_TIME_BANK_CONFIG.max_rollover_per_day_minutes),
  );
  const [bankMaxBalance, setBankMaxBalance] = useState(
    String(DEFAULT_TIME_BANK_CONFIG.max_bank_balance_minutes),
  );
  const [bankRedeemStep, setBankRedeemStep] = useState(
    String(DEFAULT_TIME_BANK_CONFIG.redeem_step_minutes),
  );
  const [bankRewardPresets, setBankRewardPresets] = useState<string[]>([]);
  const [bankPresetDraft, setBankPresetDraft] = useState("");
  const bankPresetDraftRef = useRef("");
  bankPresetDraftRef.current = bankPresetDraft;
  const [bankConfigDirty, setBankConfigDirty] = useState(false);
  const bankConfigDirtyRef = useRef(false);
  bankConfigDirtyRef.current = bankConfigDirty;
  const [bankConfigSaving, setBankConfigSaving] = useState(false);

  // Time reserve member actions & Reward / Adjust dialog
  const [busyBankUserId, setBusyBankUserId] = useState<number | null>(null);
  const [expandedBankUsers, setExpandedBankUsers] = useState<Record<number, boolean>>({});
  const [rewardDialogOpen, setRewardDialogOpen] = useState(false);
  const [rewardUserId, setRewardUserId] = useState("");
  const [rewardMinutes, setRewardMinutes] = useState("30");
  const [rewardNote, setRewardNote] = useState("");
  const [rewardBusy, setRewardBusy] = useState(false);

  // Create / Edit dialog
  const [ruleDialogOpen, setRuleDialogOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<TimeRuleStatus | null>(null);
  const [slotInitialWindow, setSlotInitialWindow] = useState<ScheduleWindow | null>(null);

  // Freeze dialog
  const [freezeTarget, setFreezeTarget] = useState<TimeRuleStatus | null>(null);
  const [freezeDuration, setFreezeDuration] = useState<number>(60);
  const [freezeReason, setFreezeReason] = useState("");
  const [freezeBusy, setFreezeBusy] = useState(false);

  // Delete confirm dialog
  const [deletingRule, setDeletingRule] = useState<TimeRuleStatus | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);

  // Watch Log & Adjustment History dialog
  const [logRule, setLogRule] = useState<TimeRuleStatus | null>(null);

  // Custom Adjust Time with Note dialog
  const [adjustTarget, setAdjustTarget] = useState<TimeRuleStatus | null>(null);
  const [adjustDirection, setAdjustDirection] = useState<"add" | "remove">("add");
  const [adjustHours, setAdjustHours] = useState("0");
  const [adjustMins, setAdjustMins] = useState("30");
  const [adjustNote, setAdjustNote] = useState("");
  const [adjustBusy, setAdjustBusy] = useState(false);

  const hydrateBankConfigForm = useCallback((cfg: ScreenTimeBankConfig) => {
    const enabled = Boolean(cfg.enabled);
    setBankEnabled(enabled);
    setBankRolloverEnabled(Boolean(cfg.rollover_enabled));
    const maxRollover =
      !enabled && (!cfg.max_rollover_per_day_minutes || cfg.max_rollover_per_day_minutes <= 0)
        ? DEFAULT_TIME_BANK_CONFIG.max_rollover_per_day_minutes
        : Math.max(0, cfg.max_rollover_per_day_minutes ?? DEFAULT_TIME_BANK_CONFIG.max_rollover_per_day_minutes);
    const maxBalance =
      cfg.max_bank_balance_minutes && cfg.max_bank_balance_minutes > 0
        ? cfg.max_bank_balance_minutes
        : DEFAULT_TIME_BANK_CONFIG.max_bank_balance_minutes;
    const redeemStep =
      cfg.redeem_step_minutes && cfg.redeem_step_minutes > 0
        ? cfg.redeem_step_minutes
        : DEFAULT_TIME_BANK_CONFIG.redeem_step_minutes;
    setBankMaxRollover(String(maxRollover));
    setBankMaxBalance(String(maxBalance));
    setBankRedeemStep(String(redeemStep));
    setBankRewardPresets(normalizeRewardNotePresets(cfg.reward_note_presets));
    setBankPresetDraft("");
  }, []);

  const load = useCallback(
    async (quiet = false) => {
      const reqId = ++requestIdRef.current;
      if (quiet) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const [controlsRes, bankRes, routinesRes, exceptionsRes] = await Promise.allSettled([
          api.getBinTimeControls(bin.id),
          api.getBinTimeBank(bin.id),
          api.listFamilyRoutines(bin.id),
          api.listRoutineExceptions(bin.id),
        ]);
        if (reqId !== requestIdRef.current) return;

        if (controlsRes.status === "fulfilled") {
          setView(controlsRes.value);
        } else {
          setError(getErrorMessage(controlsRes.reason, "Failed to load Time Controls."));
        }

        if (routinesRes.status === "fulfilled") {
          setRoutines(routinesRes.value);
        }
        if (exceptionsRes.status === "fulfilled") {
          setRoutineExceptions(exceptionsRes.value);
        }

        if (bankRes.status === "fulfilled") {
          setTimeBank(bankRes.value);
          setTimeBankError(null);
          if (
            !bankConfigDirtyRef.current &&
            !bankPresetDraftRef.current.trim() &&
            bankRes.value?.config
          ) {
            hydrateBankConfigForm(bankRes.value.config);
          }
        } else {
          setTimeBankError(getErrorMessage(bankRes.reason, `Failed to load ${terms.time_bank}.`));
        }
      } finally {
        if (reqId === requestIdRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [bin.id, hydrateBankConfigForm, terms.time_bank],
  );

  useEffect(() => {
    setView(null);
    setTimeBank(null);
    setTimeBankError(null);
    setError(null);
    setBankConfigDirty(false);
    hydrateBankConfigForm(DEFAULT_TIME_BANK_CONFIG);
    void load(false);
    return () => {
      requestIdRef.current += 1;
    };
  }, [load, hydrateBankConfigForm]);

  // Keep usage counters fresh every 30s while tab is visible
  useEffect(() => {
    const id = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void load(true);
      }
    }, 30_000);
    return () => window.clearInterval(id);
  }, [load]);

  async function handleEnforceNow() {
    setEnforcing(true);
    try {
      const res = await api.enforceBinTimeControlsNow(bin.id);
      toast.success(
        `Checked ${res.checked_sessions} active session${res.checked_sessions === 1 ? "" : "s"} · ${res.warnings_sent} warning${res.warnings_sent === 1 ? "" : "s"} sent · ${res.sessions_stopped} stopped.`,
      );
      await Promise.all([load(true), onRefreshOverview?.()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to run Time Controls check."));
    } finally {
      setEnforcing(false);
    }
  }

  async function handleToggleEnabled(rule: TimeRuleStatus, nextEnabled: boolean) {
    setBusyRuleId(rule.id);
    try {
      await api.updateTimeRule(bin.id, rule.id, toRuleInput(rule, nextEnabled));
      toast.success(
        nextEnabled ? `Enabled "${rule.name}".` : `Disabled "${rule.name}".`,
      );
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update time rule."));
    } finally {
      setBusyRuleId(null);
    }
  }

  async function handleAdjustTime(
    rule: TimeRuleStatus,
    minutes: number,
    reset = false,
    note = "",
  ): Promise<boolean> {
    setBusyRuleId(rule.id);
    try {
      await api.grantTimeRuleBonus(bin.id, rule.id, minutes, reset, note.trim());
      const noteSuffix = note.trim() ? ` (${note.trim()})` : "";
      if (reset) {
        toast.success(`Reset today's time adjustment for "${rule.name}".`);
      } else if (minutes > 0) {
        toast.success(
          `Added +${formatMinutes(minutes)} bonus time to "${rule.name}"${noteSuffix}.`,
        );
      } else {
        toast.success(
          `Removed ${formatMinutes(Math.abs(minutes))} from "${rule.name}"${noteSuffix}.`,
        );
      }
      await Promise.all([load(true), onRefreshOverview?.()]);
      return true;
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to adjust watch time."));
      return false;
    } finally {
      setBusyRuleId(null);
    }
  }

  function openAdjustDialog(rule: TimeRuleStatus, dir: "add" | "remove" = "add") {
    setAdjustTarget(rule);
    setAdjustDirection(dir);
    setAdjustHours("0");
    setAdjustMins("30");
    setAdjustNote("");
  }

  async function handleSubmitCustomAdjust(e: React.FormEvent) {
    e.preventDefault();
    if (!adjustTarget) return;
    const h = Math.max(0, Number.parseInt(adjustHours, 10) || 0);
    const m = Math.max(0, Number.parseInt(adjustMins, 10) || 0);
    const total = h * 60 + m;
    if (total <= 0) {
      toast.error("Enter at least 1 minute to add or remove.");
      return;
    }
    if (total > 1440) {
      toast.error("Single adjustment cannot exceed 24 hours (1440 minutes).");
      return;
    }
    const delta = adjustDirection === "add" ? total : -total;
    setAdjustBusy(true);
    try {
      const ok = await handleAdjustTime(adjustTarget, delta, false, adjustNote);
      if (ok) {
        setAdjustTarget(null);
        setAdjustNote("");
      }
    } finally {
      setAdjustBusy(false);
    }
  }

  async function handleUnfreeze(rule: TimeRuleStatus) {
    setBusyRuleId(rule.id);
    try {
      await api.freezeTimeRule(bin.id, rule.id, 0, "");
      toast.success(`Unfroze "${rule.name}". Playback can resume now.`);
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to unfreeze rule."));
    } finally {
      setBusyRuleId(null);
    }
  }

  async function handleSubmitFreeze(e: React.FormEvent) {
    e.preventDefault();
    if (!freezeTarget) return;
    setFreezeBusy(true);
    try {
      await api.freezeTimeRule(bin.id, freezeTarget.id, freezeDuration, freezeReason.trim());
      const durationLabel =
        freezeDuration === -1
          ? "until unpaused"
          : freezeDuration === 720
            ? "for 12 hours"
            : `for ${formatMinutes(freezeDuration)}`;
      toast.success(`Froze "${freezeTarget.name}" ${durationLabel}.`);
      setFreezeTarget(null);
      setFreezeReason("");
      await Promise.all([load(true), onRefreshOverview?.()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to freeze playback."));
    } finally {
      setFreezeBusy(false);
    }
  }

  async function handleConfirmDelete() {
    if (!deletingRule) return;
    setDeleteBusy(true);
    try {
      await api.deleteTimeRule(bin.id, deletingRule.id);
      toast.success(`Deleted time rule "${deletingRule.name}".`);
      setDeletingRule(null);
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to delete time rule."));
    } finally {
      setDeleteBusy(false);
    }
  }

  function handleAddBankPreset() {
    let trimmed = bankPresetDraft.trim();
    if (!trimmed) return;
    if (trimmed.length > MAX_REWARD_NOTE_PRESET_LENGTH) {
      trimmed = trimmed.slice(0, MAX_REWARD_NOTE_PRESET_LENGTH).trim();
      if (!trimmed) return;
    }
    if (bankRewardPresets.some((p) => p.toLowerCase() === trimmed.toLowerCase())) {
      toast.info(`"${trimmed}" is already in your reward note presets.`);
      setBankPresetDraft("");
      return;
    }
    if (bankRewardPresets.length >= MAX_REWARD_NOTE_PRESETS) {
      toast.error(`You can configure up to ${MAX_REWARD_NOTE_PRESETS} reward note presets.`);
      return;
    }
    setBankRewardPresets((prev) => [...prev, trimmed]);
    setBankPresetDraft("");
    setBankConfigDirty(true);
  }

  function handleRemoveBankPreset(preset: string) {
    setBankRewardPresets((prev) => prev.filter((p) => p !== preset));
    setBankConfigDirty(true);
  }

  async function handleSaveBankConfig(e: React.FormEvent) {
    e.preventDefault();
    if (!canEditRules) return;
    const maxRollover = Math.max(0, Number.parseInt(bankMaxRollover, 10) || 0);
    const maxBalance = Math.max(15, Number.parseInt(bankMaxBalance, 10) || 180);
    const redeemStep = Math.max(5, Number.parseInt(bankRedeemStep, 10) || 15);
    if (maxRollover > 720) {
      toast.error("Max daily rollover cannot exceed 720 minutes (12 hours).");
      return;
    }
    if (maxBalance > 10080) {
      toast.error("Max bank balance cannot exceed 10,080 minutes (1 week).");
      return;
    }
    const finalPresets = normalizeRewardNotePresets(
      bankPresetDraft.trim() ? [...bankRewardPresets, bankPresetDraft] : bankRewardPresets,
    );
    setBankConfigSaving(true);
    try {
      const updated = await api.updateBinTimeBankConfig(bin.id, {
        enabled: bankEnabled,
        rollover_enabled: bankRolloverEnabled,
        max_rollover_per_day_minutes: maxRollover,
        max_bank_balance_minutes: maxBalance,
        redeem_step_minutes: redeemStep,
        reward_note_presets: finalPresets,
      });
      setTimeBank(updated);
      setTimeBankError(null);
      if (updated?.config) {
        hydrateBankConfigForm(updated.config);
      }
      setBankConfigDirty(false);
      toast.success(`Saved ${terms.time_bank} settings.`);
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to save ${terms.time_bank} settings.`));
    } finally {
      setBankConfigSaving(false);
    }
  }

  async function handleQuickEnableBank() {
    if (!canEditRules) return;
    const base = timeBank?.config ?? DEFAULT_TIME_BANK_CONFIG;
    setBankConfigSaving(true);
    try {
      const updated = await api.updateBinTimeBankConfig(bin.id, {
        enabled: true,
        rollover_enabled: base.rollover_enabled ?? true,
        max_rollover_per_day_minutes:
          base.max_rollover_per_day_minutes || DEFAULT_TIME_BANK_CONFIG.max_rollover_per_day_minutes,
        max_bank_balance_minutes:
          base.max_bank_balance_minutes || DEFAULT_TIME_BANK_CONFIG.max_bank_balance_minutes,
        redeem_step_minutes:
          base.redeem_step_minutes || DEFAULT_TIME_BANK_CONFIG.redeem_step_minutes,
        reward_note_presets: normalizeRewardNotePresets(base.reward_note_presets),
      });
      setTimeBank(updated);
      setTimeBankError(null);
      if (updated?.config) {
        hydrateBankConfigForm(updated.config);
      }
      setBankConfigDirty(false);
      toast.success(`Enabled ${terms.time_bank} & ${terms.reward}s.`);
      setViewMode("bank");
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to enable ${terms.time_bank}.`));
    } finally {
      setBankConfigSaving(false);
    }
  }

  async function handleQuickBankDeposit(member: MemberScreenTimeBankView, minutes: number) {
    if (!canOperateDayToDay) return;
    setBusyBankUserId(member.user_id);
    try {
      const updated = await api.adjustBinTimeBank(bin.id, {
        user_id: member.user_id,
        minutes,
        note: "Quick reward",
      });
      setTimeBank(updated);
      toast.success(
        `Deposited +${formatMinutes(minutes)} into ${member.username}'s ${terms.time_bank}.`,
      );
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to deposit ${terms.reward.toLowerCase()} minutes.`));
    } finally {
      setBusyBankUserId(null);
    }
  }

  function openRewardDialog(member?: MemberScreenTimeBankView, initialMinutes = 30) {
    const fallbackMember = (timeBank?.members ?? [])[0];
    const target = member ?? fallbackMember;
    setRewardUserId(target ? String(target.user_id) : "");
    setRewardMinutes(String(initialMinutes));
    setRewardNote("");
    setRewardDialogOpen(true);
  }

  async function handleSubmitRewardAdjust(e: React.FormEvent) {
    e.preventDefault();
    const uid = Number.parseInt(rewardUserId, 10);
    if (!Number.isFinite(uid) || uid <= 0) {
      toast.error("Select a Bin member.");
      return;
    }
    const mins = Number.parseInt(rewardMinutes, 10);
    if (!Number.isFinite(mins) || mins === 0) {
      toast.error("Enter a non-zero number of minutes (positive to deposit, negative to deduct).");
      return;
    }
    if (Math.abs(mins) > 1440) {
      toast.error("Single bank adjustment cannot exceed 24 hours (1440 minutes).");
      return;
    }
    const memberName =
      (timeBank?.members ?? []).find((m) => m.user_id === uid)?.username ?? `Member #${uid}`;
    setRewardBusy(true);
    try {
      const updated = await api.adjustBinTimeBank(bin.id, {
        user_id: uid,
        minutes: mins,
        note: rewardNote.trim() || undefined,
      });
      setTimeBank(updated);
      const noteSuffix = rewardNote.trim() ? ` (${rewardNote.trim()})` : "";
      if (mins > 0) {
        toast.success(
          `Deposited +${formatMinutes(mins)} into ${memberName}'s ${terms.time_bank}${noteSuffix}.`,
        );
      } else {
        toast.success(
          `Deducted ${formatMinutes(Math.abs(mins))} from ${memberName}'s ${terms.time_bank}${noteSuffix}.`,
        );
      }
      setRewardDialogOpen(false);
      setRewardNote("");
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to adjust ${terms.time_bank}.`));
    } finally {
      setRewardBusy(false);
    }
  }

  const rules = useMemo(() => view?.rules ?? [], [view]);
  const summary = view?.summary;
  const bankMembers = useMemo(() => timeBank?.members ?? [], [timeBank]);
  const totalBankedMinutes = useMemo(
    () => bankMembers.reduce((acc, m) => acc + Math.max(0, m.balance_minutes ?? 0), 0),
    [bankMembers],
  );
  const bankRedeemStepOptions = useMemo(() => {
    const base = [15, 30, 60];
    const current = Number.parseInt(bankRedeemStep, 10);
    if (Number.isFinite(current) && current > 0 && !base.includes(current)) {
      return [...base, current].sort((a, b) => a - b);
    }
    return base;
  }, [bankRedeemStep]);
  const selectedRewardMember = useMemo(
    () => bankMembers.find((m) => String(m.user_id) === rewardUserId) ?? null,
    [bankMembers, rewardUserId],
  );
  const parsedRewardMinutes = Number.parseInt(rewardMinutes, 10) || 0;
  const configuredRewardPresets = useMemo(
    () => normalizeRewardNotePresets(timeBank?.config.reward_note_presets),
    [timeBank?.config.reward_note_presets],
  );
  const allBankTxs = useMemo(
    () =>
      bankMembers
        .flatMap((m) => m.transactions ?? [])
        .sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp)),
    [bankMembers],
  );

  const rewardNoteSuggestions = useMemo(() => {
    const isDeducting = parsedRewardMinutes < 0;
    const desiredKind: ScreenTimeBankTxKind = isDeducting ? "deduct" : "deposit";
    const chipSeen = new Set<string>();
    const chips: string[] = [];
    let hasPresets = false;
    let hasRecent = false;

    const pushChip = (raw: string | undefined, fromRecent: boolean) => {
      const note = raw?.trim();
      if (!note || chips.length >= MAX_SUGGESTION_CHIPS) return;
      const key = note.toLowerCase();
      if (chipSeen.has(key)) return;
      chipSeen.add(key);
      chips.push(note);
      if (fromRecent) hasRecent = true;
      else hasPresets = true;
    };

    if (!isDeducting) {
      for (const preset of configuredRewardPresets) {
        pushChip(preset, false);
      }
    }

    const matchingReal: string[] = [];
    const anyReal: string[] = [];
    const anyAll: string[] = [];
    for (const tx of allBankTxs) {
      if (tx.kind !== "deposit" && tx.kind !== "deduct") continue;
      const note = tx.note?.trim();
      if (!note) continue;
      anyAll.push(note);
      const isGenericQuick = note.toLowerCase() === "quick reward";
      if (!isGenericQuick) {
        anyReal.push(note);
        if (tx.kind === desiredKind) {
          matchingReal.push(note);
        }
      }
    }

    const recentSource =
      matchingReal.length > 0 ? matchingReal : anyReal.length > 0 ? anyReal : [];
    for (const note of recentSource) {
      pushChip(note, true);
    }
    if (chips.length === 0) {
      for (const note of anyAll) {
        pushChip(note, true);
      }
    }

    // Datalist includes all configured presets plus all unique past entry notes.
    const dlSeen = new Set<string>();
    const datalist: string[] = [];
    const pushDatalist = (raw: string | undefined) => {
      const note = raw?.trim();
      if (!note) return;
      const key = note.toLowerCase();
      if (dlSeen.has(key)) return;
      dlSeen.add(key);
      datalist.push(note);
    };
    for (const preset of configuredRewardPresets) {
      pushDatalist(preset);
    }
    for (const note of anyReal.length > 0 ? anyReal : anyAll) {
      pushDatalist(note);
    }

    return { chips, hasPresets, hasRecent, datalist };
  }, [configuredRewardPresets, allBankTxs, parsedRewardMinutes]);

  const adjustNoteSuggestions = useMemo(() => {
    const isAdding = adjustDirection === "add";
    const byId = new Map<string, { timestamp: string; minutes: number; reset?: boolean; note?: string }>();
    for (const rule of rules) {
      for (const adj of [...(rule.adjustments ?? []), ...(rule.today_adjustments ?? [])]) {
        if (!byId.has(adj.id)) byId.set(adj.id, adj);
      }
    }
    const sortedAdjs = Array.from(byId.values()).sort(
      (a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp),
    );

    const isSystemAdjustmentNote = (note: string) => {
      const lower = note.toLowerCase();
      return lower === "reset to base limit" || lower.startsWith("redeemed from ");
    };

    const matchingNotes: string[] = [];
    const anyNotes: string[] = [];
    for (const adj of sortedAdjs) {
      if (adj.reset) continue;
      const note = adj.note?.trim();
      if (!note || isSystemAdjustmentNote(note)) continue;
      anyNotes.push(note);
      if ((isAdding && adj.minutes > 0) || (!isAdding && adj.minutes < 0)) {
        matchingNotes.push(note);
      }
    }

    const chipSeen = new Set<string>();
    const chips: string[] = [];
    let hasPresets = false;
    let hasRecent = false;

    const pushChip = (raw: string | undefined, fromRecent: boolean) => {
      const note = raw?.trim();
      if (!note || chips.length >= MAX_SUGGESTION_CHIPS) return;
      const key = note.toLowerCase();
      if (chipSeen.has(key)) return;
      chipSeen.add(key);
      chips.push(note);
      if (fromRecent) hasRecent = true;
      else hasPresets = true;
    };

    if (isAdding) {
      for (const preset of configuredRewardPresets) {
        pushChip(preset, false);
      }
    }
    for (const note of matchingNotes.length > 0 ? matchingNotes : anyNotes) {
      pushChip(note, true);
    }

    const dlSeen = new Set<string>();
    const datalist: string[] = [];
    const pushDatalist = (raw: string | undefined) => {
      const note = raw?.trim();
      if (!note) return;
      const key = note.toLowerCase();
      if (dlSeen.has(key)) return;
      dlSeen.add(key);
      datalist.push(note);
    };
    if (isAdding) {
      for (const preset of configuredRewardPresets) {
        pushDatalist(preset);
      }
    }
    for (const note of matchingNotes) pushDatalist(note);
    for (const note of anyNotes) pushDatalist(note);
    if (!isAdding) {
      for (const preset of configuredRewardPresets) {
        pushDatalist(preset);
      }
    }

    return { chips, hasPresets, hasRecent, datalist };
  }, [rules, configuredRewardPresets, adjustDirection]);
  const scheduledRulesCount = useMemo(
    () => rules.filter((r) => (r.allowed_windows?.length ?? 0) > 0).length,
    [rules],
  );

  const timeControlTabs: ReadonlyArray<SegmentedTabItem<"list" | "calendar" | "bank">> = useMemo(
    () => [
      {
        value: "list",
        label: "Rules",
        icon: LayoutList,
        badge: rules.length,
      },
      {
        value: "calendar",
        label: "Week Calendar",
        icon: CalendarDays,
        badge: scheduledRulesCount,
      },
      {
        value: "bank",
        label: terms.time_bank,
        icon: PiggyBank,
        badge: timeBank
          ? timeBank.config.enabled
            ? formatMinutes(totalBankedMinutes)
            : "Off"
          : undefined,
        badgeVariant:
          timeBank?.config.enabled && totalBankedMinutes > 0 ? "primary" : "default",
      },
    ],
    [rules.length, scheduledRulesCount, timeBank, totalBankedMinutes, terms.time_bank],
  );

  if (loading && !view) {
    return <LoadingView label={`Loading ${terms.schedules}...`} />;
  }

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{bin.name}</Badge>
            {isHelper && (
              <Badge variant="info">
                <ShieldCheck className="h-3 w-3" />
                {terms.helper_role}
              </Badge>
            )}
            {summary && summary.enforcement_interval_seconds > 0 && (
              <Badge variant="outline" className="tabular-nums">
                Auto-checks every {summary.enforcement_interval_seconds}s
              </Badge>
            )}
            {summary?.history_degraded && (
              <Badge
                variant="warning"
                title={
                  summary.history_error ||
                  "Playback history could not be fully fetched; usage totals may be incomplete."
                }
              >
                <AlertTriangle className="h-3 w-3" />
                History Degraded
              </Badge>
            )}
            {summary?.last_enforced_at && (
              <span
                className="text-muted-foreground text-xs"
                title={formatDateTime(summary.last_enforced_at)}
              >
                Last checked {formatRelativeTime(summary.last_enforced_at)}
              </span>
            )}
          </div>
        }
        title={terms.schedules}
        subtitle={`Manage ${terms.schedules.toLowerCase()}, device filters, daily and weekly watch-time budgets, ${terms.time_bank.toLowerCase()} ${terms.reward.toLowerCase()}s, and instant pause or bonus controls.`}
        actions={
          <>
            <Button variant="outline" onClick={() => void load(true)} disabled={refreshing}>
              <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
              Refresh
            </Button>
            {canOperateDayToDay && (
              <Button
                variant="secondary"
                onClick={() => void handleEnforceNow()}
                disabled={enforcing}
              >
                <ShieldCheck className="h-4 w-4" />
                {enforcing ? "Checking..." : "Run Check Now"}
              </Button>
            )}
            {canEditRules && (
              <>
                <Button
                  onClick={() => {
                    setEditingRoutine(null);
                    setRoutineDialogOpen(true);
                  }}
                >
                  <Sparkles className="h-4 w-4" />
                  Set Up Schedule
                </Button>
                <Button
                  variant="outline"
                  onClick={() => {
                    setEditingRule(null);
                    setSlotInitialWindow(null);
                    setRuleDialogOpen(true);
                  }}
                >
                  <Plus className="h-4 w-4" />
                  Advanced Rule
                </Button>
              </>
            )}
          </>
        }
      />

      {error && <ErrorBanner message={error} onRetry={() => void load(false)} />}

      {!canEnforce && (
        <div
          role="status"
          className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2.5 rounded-xl border px-4 py-2.5 text-xs"
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0 leading-relaxed">
            <strong>Enforcement suspended — read-only view:</strong> Stored {terms.schedules.toLowerCase()} remain configured, but the watchdog cannot enforce them.
            {!canSessionsControl && <> Approve <code className="font-mono">admin:sessions:control</code> for playback control.</>}
            {!canSeeSessions && <> Session visibility also requires <code className="font-mono">admin:sessions:summary:read</code> or <code className="font-mono">admin:monitor:read</code>.</>}
            {" "}Ask the server administrator to review Bins permissions.
          </div>
        </div>
      )}

      {summary?.history_degraded && (
        <div
          role="status"
          className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2.5 rounded-xl border px-4 py-2.5 text-xs"
        >
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
          <div className="min-w-0 leading-relaxed">
            <span className="font-semibold">Playback history degraded:</span>{" "}
            {summary.history_error ||
              "Watch-time history could not be fully fetched from Silo; today's usage totals may be incomplete."}
          </div>
        </div>
      )}

      {/* Unified Segmented Tabs (Rules | Week Calendar | Time Reserve) */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <SegmentedTabs
          items={timeControlTabs}
          value={viewMode}
          onValueChange={setViewMode}
          ariaLabel="Time controls sections"
        />
        <p className="text-muted-foreground text-xs">
          {viewMode === "calendar"
            ? "Weekly grid of viewing windows, device filters, and curfew hours."
            : viewMode === "bank"
              ? `Grant ${terms.reward.toLowerCase()} minutes into member ${terms.time_bank.toLowerCase()}s and roll over unused daily watch time.`
              : "Rule cards with today's usage, device filters, quick +/- adjustments, and freeze controls."}
        </p>
      </div>

      {/* HH-02: Quick Schedules lead card */}
      {viewMode === "list" && (
        <Card className="border-primary/25 bg-primary/[0.03]">
          <CardContent className="flex flex-col gap-3.5 p-4">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="min-w-0 space-y-1">
                <div className="flex items-center gap-2">
                  <Sparkles className="text-primary h-4 w-4 shrink-0" />
                  <h2 className="text-sm font-semibold">Quick Schedules</h2>
                  <Badge variant="secondary" className="text-[0.68rem] tabular-nums">
                    {routines.length}
                  </Badge>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Quickly set weeknight cutoffs, weekend cutoffs, and optional daily watch-time
                  limits in plain English — existing custom device and advanced rules stay
                  untouched.
                </p>
              </div>
              {canEditRules && (
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => setRoutineExceptionDialogOpen(true)}
                  >
                    <CalendarDays className="h-3.5 w-3.5" />
                    {terms.date_exception}
                  </Button>
                  <Button
                    size="sm"
                    onClick={() => {
                      setEditingRoutine(null);
                      setRoutineDialogOpen(true);
                    }}
                  >
                    <Sparkles className="h-3.5 w-3.5" />
                    Set Up Schedule
                  </Button>
                </div>
              )}
            </div>

            {routines.length === 0 ? (
              <div className="border-border/70 bg-background/60 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-dashed px-3.5 py-3 text-xs">
                <span className="text-muted-foreground">
                  No quick schedules set up yet. Unselected members stay unrestricted.
                </span>
                {canEditRules && (
                  <Button
                    size="xs"
                    variant="secondary"
                    onClick={() => {
                      setEditingRoutine(null);
                      setRoutineDialogOpen(true);
                    }}
                  >
                    Create first schedule
                  </Button>
                )}
              </div>
            ) : (
              <div className="grid gap-2.5 md:grid-cols-2">
                {routines.map((rt) => {
                  const busy = busyRoutineId === rt.id;
                  return (
                    <div
                      key={rt.id}
                      className="border-border bg-background/80 flex flex-col justify-between gap-2.5 rounded-xl border p-3.5"
                    >
                      <div className="space-y-1.5">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex min-w-0 items-center gap-2">
                            <span className="truncate text-sm font-semibold">{rt.name}</span>
                            <Badge variant={rt.enabled ? (canEnforce ? "success" : "warning") : "secondary"} className="text-[0.65rem]">
                              {rt.enabled ? (canEnforce ? "Active" : "Configured · Suspended") : "Paused"}
                            </Badge>
                          </div>
                          <span className="text-muted-foreground text-[0.7rem]">{rt.timezone}</span>
                        </div>
                        <p className="text-foreground/90 text-xs leading-relaxed">
                          {rt.plain_summary ||
                            `${(rt.targets ?? []).length} profile(s) · ${
                              rt.daily_limit_minutes > 0
                                ? `${formatMinutes(rt.daily_limit_minutes)}/day`
                                : `${terms.schedule_closed} only`
                            }`}
                        </p>
                      </div>
                      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-2">
                        <div className="flex items-center gap-2">
                          {canEditRules && (
                            <>
                              <Switch
                                id={`routine-toggle-${rt.id}`}
                                checked={rt.enabled}
                                disabled={busy}
                                onCheckedChange={async (checked) => {
                                  setBusyRoutineId(rt.id);
                                  try {
                                    await api.updateFamilyRoutine(bin.id, rt.id, {
                                      name: rt.name,
                                      enabled: checked,
                                      timezone: rt.timezone,
                                      targets: (rt.targets ?? []).map((t) => ({
                                        user_id: t.user_id,
                                        profile_id: t.profile_id || undefined,
                                      })),
                                      school_nights: rt.school_nights ?? [0, 1, 2, 3, 4],
                                      wake_time: rt.wake_time,
                                      school_bedtime: rt.school_bedtime,
                                      weekend_bedtime: rt.weekend_bedtime,
                                      daily_limit_minutes: rt.daily_limit_minutes,
                                      weekend_limit_minutes: rt.weekend_limit_minutes,
                                      grace_minutes: rt.grace_minutes,
                                    });
                                    toast.success(
                                      checked
                                        ? `Enabled schedule "${rt.name}".`
                                        : `Paused schedule "${rt.name}".`,
                                    );
                                    await Promise.all([load(true), onRefreshOverview?.()]);
                                  } catch (err) {
                                    toast.error(getErrorMessage(err, "Failed to update schedule."));
                                  } finally {
                                    setBusyRoutineId(null);
                                  }
                                }}
                              />
                              <Label
                                htmlFor={`routine-toggle-${rt.id}`}
                                className="text-muted-foreground cursor-pointer text-xs"
                              >
                                Active
                              </Label>
                            </>
                          )}
                        </div>
                        {canEditRules && (
                          <div className="flex items-center gap-1.5">
                            <Button
                              size="xs"
                              variant="outline"
                              onClick={() => {
                                setEditingRoutine(rt);
                                setRoutineDialogOpen(true);
                              }}
                            >
                              <Pencil className="h-3 w-3" />
                              Edit
                            </Button>
                            <Button
                              size="xs"
                              variant="ghost"
                              className="text-destructive-label hover:text-destructive-label"
                              onClick={() => setDeletingRoutine(rt)}
                            >
                              <Trash2 className="h-3 w-3" />
                            </Button>
                          </div>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}

            {/* HH-19: Active & Upcoming Schedule Exceptions */}
            {routineExceptions.filter((ex) => ex.status === "active" || ex.status === "upcoming").length > 0 && (
              <div className="border-border/70 space-y-2 border-t pt-3">
                <div className="flex items-center gap-2 text-xs font-semibold">
                  <CalendarDays className="text-primary h-3.5 w-3.5" />
                  <span>Scheduled {terms.date_exception}s</span>
                  <Badge variant="info" className="px-1.5 py-0 text-[0.65rem] tabular-nums">
                    {routineExceptions.filter((ex) => ex.status === "active" || ex.status === "upcoming").length}
                  </Badge>
                </div>
                <div className="space-y-2">
                  {routineExceptions
                    .filter((ex) => ex.status === "active" || ex.status === "upcoming")
                    .map((ex) => (
                      <div
                        key={ex.id}
                        className="border-border bg-background/85 flex flex-col gap-2 rounded-xl border px-3.5 py-2.5 text-xs sm:flex-row sm:items-center sm:justify-between"
                      >
                        <div className="min-w-0 space-y-0.5">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-semibold text-foreground">{ex.name}</span>
                            <Badge
                              variant={ex.status === "active" ? "success" : "info"}
                              className="px-1.5 py-0 text-[0.65rem] capitalize"
                            >
                              {ex.status}
                            </Badge>
                            <span className="text-muted-foreground tabular-nums">
                              {ex.start_date === ex.end_date
                                ? ex.start_date
                                : `${ex.start_date} – ${ex.end_date}`}
                            </span>
                          </div>
                          <p className="text-muted-foreground">{ex.plain_summary}</p>
                        </div>
                        {canEditRules && (
                          <Button
                            size="xs"
                            variant="outline"
                            className="shrink-0"
                            disabled={cancellingExceptionId === ex.id}
                            onClick={async () => {
                              setCancellingExceptionId(ex.id);
                              try {
                                await api.cancelRoutineException(bin.id, ex.id);
                                toast.success(
                                  `Ended ${terms.date_exception.toLowerCase()} "${ex.name}".`,
                                );
                                await Promise.all([load(true), onRefreshOverview?.()]);
                              } catch (err) {
                                toast.error(getErrorMessage(err, "Failed to cancel exception."));
                              } finally {
                                setCancellingExceptionId(null);
                              }
                            }}
                          >
                            End Early
                          </Button>
                        )}
                      </div>
                    ))}
                </div>
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {/* Top KPI Strip (shown on Rules & Week Calendar views) */}
      {viewMode !== "bank" && (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
          <KpiCard
            label="Enabled Rules"
            value={summary?.active_rules ?? 0}
            icon={Clock}
            subtext={`of ${rules.length} configured rule${rules.length === 1 ? "" : "s"}`}
          />
          <KpiCard
            label="Currently Frozen"
            value={summary?.frozen_count ?? 0}
            icon={Snowflake}
            badge={
              (summary?.frozen_count ?? 0) > 0 ? (
                <Badge variant="info">
                  <Snowflake className="h-3 w-3" />
                  {canEnforce ? "Paused" : "Suspended"}
                </Badge>
              ) : undefined
            }
            subtext={
              (summary?.frozen_count ?? 0) > 0
                ? canEnforce ? "Playback paused for frozen scopes" : "Freeze configured; enforcement suspended"
                : "No active manual freezes"
            }
          />
          <KpiCard
            label="On-Screen Warnings Today"
            value={summary?.warnings_sent_today ?? 0}
            icon={Bell}
            subtext="Milestone reminders sent to players"
          />
          <KpiCard
            label="Automatic Stops Today"
            value={summary?.stops_today ?? 0}
            icon={OctagonX}
            subtext={
              summary?.last_enforced_at
                ? `Last enforced ${formatRelativeTime(summary.last_enforced_at)}`
                : "Stops triggered by curfews or caps"
            }
          />
        </div>
      )}

      {/* Compact Time Reserve Callout when disabled on Rules / Calendar views */}
      {viewMode !== "bank" && timeBank && !timeBank.config.enabled && (
        <div className="border-border bg-surface/60 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 text-xs">
          <div className="flex items-start gap-2.5">
            <PiggyBank className="text-primary mt-0.5 h-4 w-4 shrink-0" />
            <div>
              <span className="font-semibold text-foreground">
                {terms.time_bank} &amp; {terms.reward}s is currently off
              </span>
              <p className="text-muted-foreground mt-0.5">
                Let members roll over unused daily minutes and earn bonus {terms.reward.toLowerCase()} screen time.
              </p>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {canEditRules && (
              <Button
                size="xs"
                onClick={() => void handleQuickEnableBank()}
                disabled={bankConfigSaving}
              >
                <Sparkles className="h-3.5 w-3.5" />
                {bankConfigSaving ? "Enabling..." : `Enable ${terms.time_bank}`}
              </Button>
            )}
            <Button size="xs" variant="outline" onClick={() => setViewMode("bank")}>
              Open {terms.time_bank}
            </Button>
          </div>
        </div>
      )}

      {/* Active View: Time Reserve, Rules List, or Week Calendar */}
      {viewMode === "bank" ? (
        <div className="space-y-6">
          {timeBankError && <ErrorBanner message={timeBankError} onRetry={() => void load(false)} />}

          {/* Rollover & Bank Settings Card */}
          <Card className="py-5">
            <CardContent className="space-y-4">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="space-y-0.5">
                  <div className="flex items-center gap-2">
                    <PiggyBank className="text-primary h-4 w-4 shrink-0" />
                    <h3 className="text-sm font-semibold">Rollover &amp; {terms.time_bank} Settings</h3>
                    <Badge variant={timeBank?.config.enabled ? "success" : "secondary"}>
                      {timeBank?.config.enabled ? "Enabled" : "Disabled"}
                    </Badge>
                  </div>
                  <p className="text-muted-foreground text-xs">
                    Configure daily unused-time rollover caps, maximum saved balance, and how
                    members redeem banked minutes toward their daily budget.
                  </p>
                </div>
              </div>

              {canEditRules ? (
                <form onSubmit={handleSaveBankConfig} className="space-y-4">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="border-border bg-surface/50 flex items-start gap-2.5 rounded-lg border px-3.5 py-3">
                      <Switch
                        id="tb-enabled"
                        checked={bankEnabled}
                        onCheckedChange={(checked) => {
                          setBankEnabled(checked);
                          setBankConfigDirty(true);
                        }}
                        className="mt-0.5 shrink-0"
                      />
                      <div>
                        <Label htmlFor="tb-enabled" className="cursor-pointer text-xs font-semibold">
                          Enable {terms.time_bank}
                        </Label>
                        <p className="text-muted-foreground text-[0.7rem]">
                          Allows {terms.reward.toLowerCase()} deposits, deductions, and member self-redemption in My {terms.group_singular}.
                        </p>
                      </div>
                    </div>

                    <div className="border-border bg-surface/50 flex items-start gap-2.5 rounded-lg border px-3.5 py-3">
                      <Switch
                        id="tb-rollover"
                        checked={bankRolloverEnabled}
                        onCheckedChange={(checked) => {
                          setBankRolloverEnabled(checked);
                          setBankConfigDirty(true);
                        }}
                        className="mt-0.5 shrink-0"
                      />
                      <div>
                        <Label htmlFor="tb-rollover" className="cursor-pointer text-xs font-semibold">
                          Auto-Rollover Unused Daily Minutes
                        </Label>
                        <p className="text-muted-foreground text-[0.7rem]">
                          Automatically banks leftover daily budget at the end of each day.
                        </p>
                      </div>
                    </div>
                  </div>

                  <div className="grid gap-4 sm:grid-cols-3">
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="tb-max-rollover" className="text-xs">
                        Max Daily Rollover (min)
                      </Label>
                      <Input
                        id="tb-max-rollover"
                        type="number"
                        min={0}
                        max={720}
                        value={bankMaxRollover}
                        onChange={(e) => {
                          setBankMaxRollover(e.target.value);
                          setBankConfigDirty(true);
                        }}
                      />
                      <span className="text-muted-foreground text-[0.7rem] tabular-nums">
                        Up to {formatMinutes(Math.max(0, Number.parseInt(bankMaxRollover, 10) || 0))} per day
                      </span>
                    </div>

                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="tb-max-balance" className="text-xs">
                        Max Bank Balance (min)
                      </Label>
                      <Input
                        id="tb-max-balance"
                        type="number"
                        min={15}
                        max={10080}
                        value={bankMaxBalance}
                        onChange={(e) => {
                          setBankMaxBalance(e.target.value);
                          setBankConfigDirty(true);
                        }}
                      />
                      <span className="text-muted-foreground text-[0.7rem] tabular-nums">
                        Cap of {formatMinutes(Math.max(0, Number.parseInt(bankMaxBalance, 10) || 0))} per member
                      </span>
                    </div>

                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="tb-redeem-step" className="text-xs">
                        Member Redeem Step (min)
                      </Label>
                      <Select
                        value={bankRedeemStep}
                        onValueChange={(val) => {
                          setBankRedeemStep(val);
                          setBankConfigDirty(true);
                        }}
                      >
                        <SelectTrigger id="tb-redeem-step" className="w-full">
                          <SelectValue placeholder="Choose step" />
                        </SelectTrigger>
                        <SelectContent>
                          {bankRedeemStepOptions.map((step) => (
                            <SelectItem key={step} value={String(step)}>
                              {formatMinutes(step)} increments
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <span className="text-muted-foreground text-[0.7rem]">
                        Increment members redeem in My Bin
                      </span>
                    </div>
                  </div>

                  {/* Configurable Reward Note Presets (Pill-Tag Editor) */}
                  <div className="border-border/60 flex flex-col gap-1.5 border-t pt-3.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Label htmlFor="tb-reward-preset" className="text-xs">
                        Reward Note Presets{" "}
                        <span className="text-muted-foreground font-normal">(optional)</span>
                      </Label>
                      {bankRewardPresets.length > 0 && (
                        <Badge variant="secondary" className="tabular-nums">
                          {bankRewardPresets.length} / {MAX_REWARD_NOTE_PRESETS}
                        </Badge>
                      )}
                    </div>
                    <div className="flex items-center gap-2">
                      <Input
                        id="tb-reward-preset"
                        value={bankPresetDraft}
                        onChange={(e) => setBankPresetDraft(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter") {
                            e.preventDefault();
                            handleAddBankPreset();
                          }
                        }}
                        placeholder="Add a preset note (e.g. Watch bonus)"
                        maxLength={MAX_REWARD_NOTE_PRESET_LENGTH}
                        className="flex-1"
                      />
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        disabled={
                          !bankPresetDraft.trim() ||
                          bankRewardPresets.length >= MAX_REWARD_NOTE_PRESETS
                        }
                        onClick={handleAddBankPreset}
                      >
                        <Plus className="h-3.5 w-3.5" />
                        Add
                      </Button>
                    </div>
                    {bankRewardPresets.length > 0 && (
                      <div className="flex flex-wrap gap-1.5 pt-0.5">
                        {bankRewardPresets.map((preset) => (
                          <span
                            key={preset}
                            className="border-primary/30 bg-primary/10 text-primary inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[0.72rem] font-medium"
                          >
                            <span>{preset}</span>
                            <button
                              type="button"
                              aria-label={`Remove ${preset}`}
                              onClick={() => handleRemoveBankPreset(preset)}
                              className="rounded-xs opacity-75 transition-opacity hover:opacity-100"
                            >
                              <X className="h-3 w-3" />
                            </button>
                          </span>
                        ))}
                      </div>
                    )}
                    <span className="text-muted-foreground text-[0.7rem]">
                      Quick-fill suggestions shown when awarding time. Past entry notes are also
                      auto-suggested automatically.
                    </span>
                  </div>

                  <div className="border-border/60 flex flex-wrap items-center justify-between gap-2 border-t pt-3">
                    <span className="text-muted-foreground text-xs">
                      {bankConfigDirty || bankPresetDraft.trim().length > 0
                        ? `You have unsaved ${terms.time_bank} changes.`
                        : "Settings are up to date."}
                    </span>
                    <Button type="submit" size="sm" disabled={bankConfigSaving}>
                      <Save className="h-3.5 w-3.5" />
                      {bankConfigSaving ? "Saving..." : `Save ${terms.time_bank} Settings`}
                    </Button>
                  </div>
                </form>
              ) : (
                <div className="space-y-3">
                  <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    <div className="border-border/70 bg-surface/50 rounded-lg border px-3 py-2.5">
                      <div className="text-muted-foreground text-[0.6875rem] font-semibold tracking-wide uppercase">
                        Bank Status
                      </div>
                      <div className="mt-1 text-sm font-semibold">
                        {timeBank?.config.enabled ? "Enabled" : "Disabled"}
                      </div>
                    </div>
                    <div className="border-border/70 bg-surface/50 rounded-lg border px-3 py-2.5">
                      <div className="text-muted-foreground text-[0.6875rem] font-semibold tracking-wide uppercase">
                        Auto-Rollover
                      </div>
                      <div className="mt-1 text-sm font-semibold tabular-nums">
                        {timeBank?.config.rollover_enabled
                          ? `Up to ${formatMinutes(timeBank.config.max_rollover_per_day_minutes)}/day`
                          : "Off"}
                      </div>
                    </div>
                    <div className="border-border/70 bg-surface/50 rounded-lg border px-3 py-2.5">
                      <div className="text-muted-foreground text-[0.6875rem] font-semibold tracking-wide uppercase">
                        Max Bank Balance
                      </div>
                      <div className="mt-1 text-sm font-semibold tabular-nums">
                        {formatMinutes(
                          timeBank?.config.max_bank_balance_minutes &&
                            timeBank.config.max_bank_balance_minutes > 0
                            ? timeBank.config.max_bank_balance_minutes
                            : DEFAULT_TIME_BANK_CONFIG.max_bank_balance_minutes,
                        )}
                      </div>
                    </div>
                    <div className="border-border/70 bg-surface/50 rounded-lg border px-3 py-2.5">
                      <div className="text-muted-foreground text-[0.6875rem] font-semibold tracking-wide uppercase">
                        Redeem Step
                      </div>
                      <div className="mt-1 text-sm font-semibold tabular-nums">
                        {formatMinutes(
                          timeBank?.config.redeem_step_minutes &&
                            timeBank.config.redeem_step_minutes > 0
                            ? timeBank.config.redeem_step_minutes
                            : DEFAULT_TIME_BANK_CONFIG.redeem_step_minutes,
                        )}
                      </div>
                    </div>
                  </div>
                  {configuredRewardPresets.length > 0 && (
                    <div className="space-y-1.5">
                      <div className="text-muted-foreground text-[0.6875rem] font-semibold tracking-wide uppercase">
                        Reward Note Presets
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {configuredRewardPresets.map((preset) => (
                          <span
                            key={preset}
                            className="border-primary/30 bg-primary/10 text-primary inline-flex items-center rounded-md border px-2 py-0.5 text-[0.72rem] font-medium"
                          >
                            {preset}
                          </span>
                        ))}
                      </div>
                    </div>
                  )}
                  {isHelper && (
                    <p className="text-muted-foreground text-xs">
                      {terms.time_bank} configuration is managed by {terms.manager_role}s. You can
                      still grant {terms.reward.toLowerCase()}s and adjust member balances below.
                    </p>
                  )}
                </div>
              )}
            </CardContent>
          </Card>

          {/* Member Balances & Rewards Grid */}
          <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="text-base font-semibold">Member Balances &amp; {terms.reward}s</h3>
                <Badge variant="secondary" className="tabular-nums">
                  Total banked: {formatMinutes(totalBankedMinutes)}
                </Badge>
              </div>
              {canOperateDayToDay && bankMembers.length > 0 && (
                <Button
                  size="sm"
                  disabled={!timeBank?.config.enabled}
                  title={
                    timeBank?.config.enabled
                      ? `Deposit ${terms.reward.toLowerCase()} minutes or deduct from a member's ${terms.time_bank}`
                      : `Enable ${terms.time_bank} above first`
                  }
                  onClick={() => openRewardDialog(bankMembers[0], 30)}
                >
                  <Gift className="h-3.5 w-3.5" />
                  {terms.reward} / Adjust {terms.time_bank}
                </Button>
              )}
            </div>

            {timeBank && !timeBank.config.enabled && (
              <div className="border-warning/30 bg-warning/10 text-warning-label flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5 text-xs">
                <span>
                  {terms.time_bank} is disabled. Enable it above before depositing{" "}
                  {terms.reward.toLowerCase()} minutes or letting members redeem balances.
                </span>
                {canEditRules && (
                  <Button
                    size="xs"
                    variant="outline"
                    disabled={bankConfigSaving}
                    onClick={() => void handleQuickEnableBank()}
                  >
                    Enable Now
                  </Button>
                )}
              </div>
            )}

            {bankMembers.length === 0 ? (
              <EmptyPanel
                icon={PiggyBank}
                title={`No ${terms.group_singular} members available for ${terms.time_bank}`}
                description={`Add members to this ${terms.group_singular} to track saved rollover time and award ${terms.reward.toLowerCase()} minutes.`}
              />
            ) : (
              <div className="grid gap-4 md:grid-cols-2">
                {bankMembers.map((member) => {
                  const isBusy = busyBankUserId === member.user_id;
                  const txs = member.transactions ?? [];
                  const expanded = Boolean(expandedBankUsers[member.user_id]);
                  const maxCap = timeBank?.config.max_bank_balance_minutes ?? 0;
                  const fillPct = maxCap > 0 ? pct(member.balance_minutes, maxCap) : 0;
                  const bankIsActive = Boolean(timeBank?.config.enabled);

                  return (
                    <Card key={member.user_id} className="py-4">
                      <CardContent className="space-y-3.5">
                        {/* Member header + balance */}
                        <div className="flex items-start justify-between gap-3">
                          <div className="min-w-0 space-y-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="truncate text-sm font-semibold">
                                {member.username}
                              </span>
                              {member.sub_group_name && (
                                <Badge variant="secondary" className="text-[0.6875rem]">
                                  <Layers className="h-3 w-3" />
                                  {member.sub_group_name}
                                </Badge>
                              )}
                            </div>
                            <div className="text-muted-foreground text-xs">
                              Last rollover:{" "}
                              <span className="tabular-nums">
                                {member.last_rollover_date
                                  ? formatShortDate(member.last_rollover_date)
                                  : "None yet"}
                              </span>
                            </div>
                          </div>

                          <div className="shrink-0 text-right">
                            <div className="text-lg font-bold tabular-nums leading-none">
                              {formatMinutes(member.balance_minutes)}
                            </div>
                            <div className="text-muted-foreground mt-1 text-[0.6875rem] tabular-nums">
                              {maxCap > 0 ? `of ${formatMinutes(maxCap)} max` : "banked"}
                            </div>
                          </div>
                        </div>

                        {maxCap > 0 && <Progress value={fillPct} />}

                        {/* Quick Reward Deposit & Custom Adjust buttons */}
                        {canOperateDayToDay && (
                          <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                            <div
                              className="border-border bg-secondary/40 inline-flex items-center rounded-md border p-0.5"
                              title={
                                bankIsActive
                                  ? `Quick-deposit ${terms.reward.toLowerCase()} minutes into this member's ${terms.time_bank}`
                                  : `Enable ${terms.time_bank} first`
                              }
                            >
                              <span className="text-muted-foreground px-2 text-[0.7rem] font-medium">
                                Deposit
                              </span>
                              {([15, 30, 60] as const).map((mins) => (
                                <Button
                                  key={mins}
                                  size="xs"
                                  variant="ghost"
                                  className="h-6 px-2 tabular-nums"
                                  disabled={!bankIsActive || isBusy}
                                  onClick={() => void handleQuickBankDeposit(member, mins)}
                                >
                                  +{mins}m
                                </Button>
                              ))}
                            </div>

                            <Button
                              size="xs"
                              variant="outline"
                              disabled={!bankIsActive || isBusy}
                              onClick={() => openRewardDialog(member, 30)}
                            >
                              <Gift className="h-3.5 w-3.5" />
                              {terms.reward}
                            </Button>
                          </div>
                        )}

                        {/* Expandable Recent Transaction Ledger */}
                        <div className="border-border/60 border-t pt-2.5">
                          <button
                            type="button"
                            onClick={() =>
                              setExpandedBankUsers((prev) => ({
                                ...prev,
                                [member.user_id]: !prev[member.user_id],
                              }))
                            }
                            className="text-muted-foreground hover:text-foreground flex w-full items-center justify-between text-xs font-medium transition-colors"
                          >
                            <span className="inline-flex items-center gap-1.5">
                              <ScrollText className="h-3.5 w-3.5" />
                              Recent Transactions ({txs.length})
                            </span>
                            {expanded ? (
                              <ChevronUp className="h-3.5 w-3.5" />
                            ) : (
                              <ChevronDown className="h-3.5 w-3.5" />
                            )}
                          </button>

                          {expanded && (
                            <div className="mt-2.5 space-y-2">
                              {txs.length === 0 ? (
                                <p className="text-muted-foreground text-xs italic">
                                  No bank transactions recorded yet.
                                </p>
                              ) : (
                                txs.slice(0, 12).map((tx) => {
                                  const meta = bankTxMeta(tx.kind, tx.minutes, terms.reward);
                                  return (
                                    <div
                                      key={tx.id}
                                      className="border-border/50 bg-surface/50 flex flex-wrap items-start justify-between gap-2 rounded-lg border px-2.5 py-2 text-xs"
                                    >
                                      <div className="min-w-0 space-y-0.5">
                                        <div className="flex flex-wrap items-center gap-1.5">
                                          <Badge
                                            variant={meta.variant}
                                            className="px-1.5 py-0 text-[0.65rem] tabular-nums"
                                          >
                                            {meta.label}
                                          </Badge>
                                          {tx.note && (
                                            <span className="font-medium text-foreground">
                                              {tx.note}
                                            </span>
                                          )}
                                          {tx.kind === "redeem" && tx.target_rule_name && (
                                            <span className="text-muted-foreground">
                                              → {tx.target_rule_name}
                                            </span>
                                          )}
                                        </div>
                                        <div
                                          className="text-muted-foreground text-[0.6875rem]"
                                          title={formatDateTime(tx.timestamp)}
                                        >
                                          {tx.actor_username ||
                                            (tx.kind === "rollover"
                                              ? "Auto-rollover"
                                              : tx.kind === "redeem"
                                                ? member.username
                                                : "Manager")}{" "}
                                          · {formatRelativeTime(tx.timestamp)}
                                        </div>
                                      </div>
                                      <span className="text-muted-foreground shrink-0 text-[0.6875rem] font-medium tabular-nums">
                                        Bal {formatMinutes(tx.balance_after)}
                                      </span>
                                    </div>
                                  );
                                })
                              )}
                            </div>
                          )}
                        </div>
                      </CardContent>
                    </Card>
                  );
                })}
              </div>
            )}
          </div>
        </div>
      ) : rules.length === 0 ? (
        <EmptyPanel
          icon={Clock}
          title="No time control rules yet"
          description={`Create your first viewing schedule or daily watch-time budget for the entire ${terms.group_singular}, a ${terms.subgroup_singular}, a member, or an individual profile.`}
          action={
            canEditRules ? (
              <Button
                onClick={() => {
                  setEditingRule(null);
                  setSlotInitialWindow(null);
                  setRuleDialogOpen(true);
                }}
              >
                <Plus className="h-4 w-4" />
                New Time Rule
              </Button>
            ) : undefined
          }
        />
      ) : viewMode === "calendar" ? (
        <TimeControlsCalendarView
          rules={rules}
          subGroups={subGroups}
          members={members}
          readOnly={!canOperateDayToDay}
          canEditRules={canEditRules}
          busyRuleId={busyRuleId}
          onEditRule={(rule) => {
            setEditingRule(rule);
            setSlotInitialWindow(null);
            setRuleDialogOpen(true);
          }}
          onOpenWatchLog={(rule) => setLogRule(rule)}
          onOpenAdjust={(rule) => openAdjustDialog(rule, "add")}
          onOpenFreeze={(rule) => {
            setFreezeTarget(rule);
            setFreezeDuration(60);
            setFreezeReason("");
          }}
          onUnfreeze={(rule) => handleUnfreeze(rule)}
          onToggleEnabled={(rule, nextEnabled) => handleToggleEnabled(rule, nextEnabled)}
          onCreateFromSlot={(win) => {
            setEditingRule(null);
            setSlotInitialWindow(win);
            setRuleDialogOpen(true);
          }}
        />
      ) : (
        <div className="space-y-4">
          {rules.map((rule) => {
            const isBusy = busyRuleId === rule.id;
            const scope = resolveScopeMeta(rule, subGroups, members, terms);
            const ScopeIcon = scope.icon;
            const statusMeta = rule.enabled && (!canEnforce || rule.enforcement_suspended)
              ? { variant: "warning" as const, icon: AlertTriangle, label: "Configured · Suspended" }
              : ruleStatusBadge(rule, terms.schedule_closed);
            const StatusIcon = statusMeta.icon;
            const devBadges = getRuleDeviceFilterBadges(rule);
            const DevIcon = devBadges?.icon;

            const windows = rule.allowed_windows ?? [];
            const milestones = [...(rule.warn_milestones_minutes ?? [])].sort((a, b) => b - a);
            const todayYmd = todayDateInTimezone(rule.timezone);
            const activeAdjustment =
              !rule.bonus_date || rule.bonus_date === todayYmd ? (rule.bonus_minutes ?? 0) : 0;
            const hasDailyCap =
              rule.daily_limit_minutes > 0 ||
              rule.weekend_limit_minutes > 0 ||
              rule.effective_today_limit_minutes > 0;
            const dailyPct = hasDailyCap
              ? rule.effective_today_limit_minutes > 0
                ? pct(rule.used_today_minutes, rule.effective_today_limit_minutes)
                : 100
              : 0;
            const dailyRemaining =
              rule.remaining_today_minutes != null
                ? Math.max(0, rule.remaining_today_minutes)
                : hasDailyCap
                  ? Math.max(0, rule.effective_today_limit_minutes - rule.used_today_minutes)
                  : null;

            const hasWeeklyCap = rule.weekly_limit_minutes > 0;
            const hasAnyTimeCap = hasDailyCap || hasWeeklyCap;
            const canRemoveTime =
              hasAnyTimeCap &&
              (rule.effective_today_limit_minutes > 0 ||
                (hasWeeklyCap && (rule.remaining_week_minutes ?? 1) > 0));
            const weeklyPct = hasWeeklyCap
              ? pct(rule.used_week_minutes, rule.weekly_limit_minutes)
              : 0;
            const weeklyRemaining =
              rule.remaining_week_minutes != null
                ? Math.max(0, rule.remaining_week_minutes)
                : hasWeeklyCap
                  ? Math.max(0, rule.weekly_limit_minutes - rule.used_week_minutes)
                  : null;

            return (
              <Card
                key={rule.id}
                className={cn(
                  "py-5 transition-opacity",
                  !rule.enabled && "opacity-75",
                  rule.is_frozen && "border-info/40",
                )}
              >
                <CardContent className="space-y-4">
                  {/* Top row: Toggle, Title, Scope, Timezone, Status */}
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                    <div className="flex min-w-0 items-start gap-3">
                      <div className="pt-0.5">
                        <Switch
                          checked={rule.enabled}
                          disabled={!canEditRules || isBusy}
                          aria-label={`Enable or disable ${rule.name}`}
                          onCheckedChange={(checked) => void handleToggleEnabled(rule, checked)}
                        />
                      </div>
                      <div className="min-w-0 space-y-1.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <h3 className="truncate text-base font-semibold leading-tight">
                            {rule.name}
                          </h3>
                          <Badge variant="secondary">
                            <ScopeIcon className="h-3 w-3" />
                            {scope.label}
                          </Badge>
                          {rule.enforcement_mode === "transcode_only" && (
                            <Badge variant="info">
                              <Zap className="h-3 w-3" />
                              Direct Play Only
                            </Badge>
                          )}
                          {devBadges && DevIcon && (
                            <Badge
                              variant={devBadges.mode === "exclude" ? "warning" : "outline"}
                              className={cn(
                                devBadges.mode === "include" &&
                                  "border-primary/40 bg-primary/10 text-foreground",
                              )}
                              title={devBadges.tooltip}
                            >
                              <DevIcon className="h-3 w-3" />
                              {devBadges.primaryLabel}
                            </Badge>
                          )}
                          {devBadges?.extraPatterns.map((pat) => (
                            <Badge
                              key={pat}
                              variant="outline"
                              className="font-normal"
                              title={devBadges.tooltip}
                            >
                              + &quot;{pat}&quot;
                            </Badge>
                          ))}
                          {devBadges && devBadges.overflowCount > 0 && (
                            <Badge
                              variant="outline"
                              className="text-muted-foreground font-normal tabular-nums"
                              title={devBadges.tooltip}
                            >
                              +{devBadges.overflowCount} more
                            </Badge>
                          )}
                          <Badge variant="outline" className="text-muted-foreground font-normal">
                            {rule.timezone || "UTC"}
                          </Badge>
                        </div>
                      </div>
                    </div>

                    <div className="flex shrink-0 flex-wrap items-center gap-2">
                      <Button
                        size="xs"
                        variant="outline"
                        onClick={() => setLogRule(rule)}
                        title="Inspect watched sessions and time adjustment history for this rule"
                      >
                        <ScrollText className="h-3.5 w-3.5" />
                        Watch Log
                      </Button>
                      {rule.history_degraded && (
                        <Badge
                          variant="warning"
                          title={
                            rule.history_error ||
                            "Playback history could not be fully fetched for this rule."
                          }
                        >
                          <AlertTriangle className="h-3 w-3" />
                          History Degraded
                        </Badge>
                      )}
                      <Badge variant={statusMeta.variant}>
                        <StatusIcon className="h-3 w-3" />
                        {statusMeta.label}
                      </Badge>
                    </div>
                  </div>

                  {/* Active Freeze Notice */}
                  {rule.is_frozen && (
                    <div className="border-info/35 bg-info/10 text-info-label flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3.5 py-2.5 text-xs">
                      <div className="flex items-center gap-2">
                        <Snowflake className="h-4 w-4 shrink-0" />
                        <span>
                          <strong>Playback Frozen</strong>
                          {rule.freeze_reason ? ` — ${rule.freeze_reason}` : ""}
                          {" · "}
                          {formatFrozenUntil(rule.frozen_until)}
                        </span>
                      </div>
                      {canOperateDayToDay && (
                        <Button
                          size="xs"
                          variant="outline"
                          disabled={isBusy}
                          onClick={() => void handleUnfreeze(rule)}
                        >
                          <Play className="h-3 w-3" />
                          Resume Now
                        </Button>
                      )}
                    </div>
                  )}

                  {/* Body 2-column grid: Usage Budgets + Viewing Schedule & Alerts */}
                  <div className="grid gap-4 lg:grid-cols-2">
                    {/* Watch-Time Budgets */}
                    <div className="border-border/70 bg-surface/60 space-y-3.5 rounded-xl border p-4">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-muted-foreground flex items-center gap-1.5 text-[0.7rem] font-semibold tracking-wide uppercase">
                          <Timer className="h-3.5 w-3.5" />
                          Today&apos;s Usage
                        </span>
                        <div className="flex flex-wrap items-center gap-1.5">
                          {activeAdjustment > 0 && (
                            <Badge variant="success" className="tabular-nums">
                              +{formatMinutes(activeAdjustment)} bonus
                            </Badge>
                          )}
                          {activeAdjustment < 0 && (
                            <Badge variant="dangerSoft" className="tabular-nums">
                              -{formatMinutes(Math.abs(activeAdjustment))} docked
                            </Badge>
                          )}
                          <button
                            type="button"
                            onClick={() => setLogRule(rule)}
                            className="hover:text-primary text-xs font-semibold tabular-nums underline-offset-2 hover:underline"
                            title="Click to inspect watched sessions"
                          >
                            {hasDailyCap
                              ? `${formatMinutes(rule.used_today_minutes)} / ${formatMinutes(rule.effective_today_limit_minutes)}`
                              : `${formatMinutes(rule.used_today_minutes)} watched`}
                          </button>
                        </div>
                      </div>

                      {hasDailyCap ? (
                        <div className="space-y-1.5">
                          <Progress
                            value={dailyPct}
                            indicatorClassName={
                              dailyPct >= 100
                                ? "bg-destructive"
                                : dailyPct >= 80
                                  ? "bg-warning"
                                  : undefined
                            }
                          />
                          <div className="text-muted-foreground flex flex-wrap items-center justify-between gap-2 text-xs tabular-nums">
                            <span>
                              {dailyRemaining !== null && dailyRemaining > 0 ? (
                                `${formatMinutes(dailyRemaining)} remaining today`
                              ) : rule.used_today_minutes > rule.effective_today_limit_minutes ? (
                                <span className="text-destructive-label font-medium">
                                  Over limit by{" "}
                                  {formatMinutes(
                                    rule.used_today_minutes - rule.effective_today_limit_minutes,
                                  )}
                                </span>
                              ) : (
                                "Daily limit reached"
                              )}
                            </span>
                            <span className="flex flex-wrap items-center gap-1.5">
                              {activeAdjustment !== 0 &&
                                (rule.base_today_limit_minutes ?? 0) > 0 && (
                                  <span>
                                    Base {formatMinutes(rule.base_today_limit_minutes ?? 0)}
                                  </span>
                                )}
                              {rule.weekend_limit_minutes > 0 && (
                                <span>
                                  Weekday {formatMinutes(rule.daily_limit_minutes)} · Weekend{" "}
                                  {formatMinutes(rule.weekend_limit_minutes)}
                                </span>
                              )}
                            </span>
                          </div>
                        </div>
                      ) : (
                        <p className="text-muted-foreground text-xs">
                          No daily watch-time cap configured.
                        </p>
                      )}

                      {/* Pooled per-member breakdown for subgroup / group rules */}
                      {(rule.member_usage_today?.length ?? 0) > 1 && (
                        <div className="border-border/60 bg-card/40 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-2.5 py-2 text-xs">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="text-muted-foreground inline-flex items-center gap-1 font-medium">
                              <Users className="h-3 w-3 shrink-0" />
                              Pooled ({rule.member_usage_today?.length}):
                            </span>
                            {rule.member_usage_today?.map((m) => (
                              <Badge
                                key={m.user_id}
                                variant="secondary"
                                className="font-normal tabular-nums"
                              >
                                {m.username} {formatMinutes(m.minutes_today)}
                              </Badge>
                            ))}
                          </div>
                          <button
                            type="button"
                            onClick={() => setLogRule(rule)}
                            className="text-primary text-[0.6875rem] font-medium hover:underline"
                          >
                            View sessions
                          </button>
                        </div>
                      )}

                      {/* Today's manual adjustments & notes */}
                      {(rule.today_adjustments?.length ?? 0) > 0 && (
                        <div className="border-border/60 space-y-1 border-t pt-2.5">
                          <div className="flex items-center justify-between text-[0.6875rem]">
                            <span className="text-muted-foreground font-semibold tracking-wide uppercase">
                              Today&apos;s Adjustments
                            </span>
                            <button
                              type="button"
                              onClick={() => setLogRule(rule)}
                              className="text-primary font-medium hover:underline"
                            >
                              Full history
                            </button>
                          </div>
                          <div className="space-y-1">
                            {(rule.today_adjustments ?? []).slice(0, 3).map((adj) => (
                              <div
                                key={adj.id}
                                className="flex flex-wrap items-center justify-between gap-1.5 text-xs"
                              >
                                <div className="flex min-w-0 items-center gap-1.5">
                                  <Badge
                                    variant={
                                      adj.reset
                                        ? "secondary"
                                        : adj.minutes > 0
                                          ? "success"
                                          : "dangerSoft"
                                    }
                                    className="px-1.5 py-0 text-[0.65rem] tabular-nums"
                                  >
                                    {adj.reset
                                      ? "Reset"
                                      : adj.minutes > 0
                                        ? `+${formatMinutes(adj.minutes)}`
                                        : `-${formatMinutes(Math.abs(adj.minutes))}`}
                                  </Badge>
                                  <span className="truncate text-foreground">
                                    {adj.note || (
                                      <span className="text-muted-foreground italic">
                                        Quick adjustment
                                      </span>
                                    )}
                                  </span>
                                </div>
                                <span
                                  className="text-muted-foreground shrink-0 text-[0.6875rem]"
                                  title={formatDateTime(adj.timestamp)}
                                >
                                  {adj.actor_username} · {formatRelativeTime(adj.timestamp)}
                                </span>
                              </div>
                            ))}
                          </div>
                        </div>
                      )}

                      {hasWeeklyCap && (
                        <div className="border-border/60 space-y-1.5 border-t pt-3">
                          <div className="flex items-center justify-between gap-2">
                            <span className="text-muted-foreground text-[0.7rem] font-semibold tracking-wide uppercase">
                              Weekly Usage
                            </span>
                            <span className="text-xs font-semibold tabular-nums">
                              {formatMinutes(rule.used_week_minutes)} /{" "}
                              {formatMinutes(rule.weekly_limit_minutes)}
                            </span>
                          </div>
                          <Progress
                            value={weeklyPct}
                            indicatorClassName={
                              weeklyPct >= 100
                                ? "bg-destructive"
                                : weeklyPct >= 80
                                  ? "bg-warning"
                                  : undefined
                            }
                          />
                          <div className="text-muted-foreground text-xs tabular-nums">
                            {weeklyRemaining !== null && weeklyRemaining > 0
                              ? `${formatMinutes(weeklyRemaining)} remaining this week`
                              : "Weekly limit reached"}
                          </div>
                        </div>
                      )}
                    </div>

                    {/* Viewing Schedule & Smart Alerts */}
                    <div className="border-border/70 bg-surface/60 flex flex-col justify-between gap-3 rounded-xl border p-4">
                      <div className="space-y-2">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-muted-foreground flex items-center gap-1.5 text-[0.7rem] font-semibold tracking-wide uppercase">
                            <Moon className="h-3.5 w-3.5" />
                            Viewing Schedule
                          </span>
                          <span
                            className={cn(
                              "text-xs font-medium",
                              rule.in_allowed_window
                                ? "text-success-label"
                                : "text-destructive-label",
                            )}
                          >
                            {windows.length === 0
                              ? "24/7 Open"
                              : rule.in_allowed_window
                                ? "In Allowed Hours"
                                : "Outside Hours"}
                          </span>
                        </div>

                        {windows.length === 0 ? (
                          <p className="text-muted-foreground text-xs">
                            Allowed 24/7 — no schedule curfew active.
                          </p>
                        ) : (
                          <div className="flex flex-wrap gap-1.5">
                            {windows.map((w, idx) => (
                              <Badge key={idx} variant="outline" className="font-normal tabular-nums">
                                {formatScheduleWindow(w)}
                              </Badge>
                            ))}
                          </div>
                        )}

                        {rule.next_window_change && (
                          <p className="text-muted-foreground text-xs">
                            {rule.next_window_change}
                          </p>
                        )}
                      </div>

                      <div className="border-border/60 flex flex-wrap items-center gap-x-3 gap-y-1.5 border-t pt-2.5 text-xs text-muted-foreground">
                        <span className="inline-flex items-center gap-1">
                          <Bell className="h-3 w-3 shrink-0" />
                          {milestones.length > 0
                            ? `Warn at ${milestones.map((m) => `${m}m`).join(", ")}`
                            : "No pre-stop warnings"}
                        </span>
                        <span aria-hidden="true">·</span>
                        <span>
                          {rule.finish_episode_grace_minutes > 0
                            ? `Finish current title grace: ${rule.finish_episode_grace_minutes}m`
                            : "Hard stop at cutoff"}
                        </span>
                      </div>
                    </div>
                  </div>

                  {/* Instant 1-Click Actions Footer */}
                  {canOperateDayToDay && (
                    <div className="border-border/70 flex flex-wrap items-center justify-between gap-2 border-t pt-3">
                      <div className="flex flex-wrap items-center gap-2">
                        <div
                          className="border-border bg-secondary/40 inline-flex items-center rounded-md border p-0.5"
                          title={
                            hasAnyTimeCap
                              ? "Add bonus minutes to today's watch-time limit"
                              : "Configure a daily or weekly limit first"
                          }
                        >
                          <span className="text-muted-foreground px-2 text-[0.7rem] font-medium">
                            Add
                          </span>
                          {([5, 15, 30] as const).map((mins) => (
                            <Button
                              key={`add-${mins}`}
                              size="xs"
                              variant="ghost"
                              className="h-6 px-2 tabular-nums"
                              disabled={isBusy || !hasAnyTimeCap}
                              onClick={() => void handleAdjustTime(rule, mins)}
                            >
                              +{mins}m
                            </Button>
                          ))}
                        </div>

                        <div
                          className="border-border bg-secondary/40 inline-flex items-center rounded-md border p-0.5"
                          title={
                            hasAnyTimeCap
                              ? "Remove minutes from today's watch-time limit"
                              : "Configure a daily or weekly limit first"
                          }
                        >
                          <span className="text-muted-foreground px-2 text-[0.7rem] font-medium">
                            Remove
                          </span>
                          {([5, 15, 30] as const).map((mins) => (
                            <Button
                              key={`sub-${mins}`}
                              size="xs"
                              variant="ghost"
                              className="h-6 px-2 tabular-nums"
                              disabled={isBusy || !canRemoveTime}
                              onClick={() => void handleAdjustTime(rule, -mins)}
                            >
                              -{mins}m
                            </Button>
                          ))}
                        </div>

                        <Button
                          size="sm"
                          variant="outline"
                          disabled={isBusy || !hasAnyTimeCap}
                          title={
                            hasAnyTimeCap
                              ? `Add or remove custom hours/minutes with an optional note (e.g. +30m watch bonus, -1h past ${terms.schedule_closed.toLowerCase()})`
                              : "Configure a daily or weekly limit first"
                          }
                          onClick={() => openAdjustDialog(rule, "add")}
                        >
                          <SlidersHorizontal className="h-3.5 w-3.5" />
                          Adjust / Note
                        </Button>

                        {activeAdjustment !== 0 && (
                          <Button
                            size="sm"
                            variant="ghost"
                            disabled={isBusy}
                            title="Reset today's bonus/deduction back to 0"
                            onClick={() => void handleAdjustTime(rule, 0, true, "Reset to base limit")}
                          >
                            <RotateCcw className="h-3.5 w-3.5" />
                            Reset
                          </Button>
                        )}

                        {rule.is_frozen ? (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={isBusy}
                            onClick={() => void handleUnfreeze(rule)}
                          >
                            <Play className="h-3.5 w-3.5" />
                            Unfreeze
                          </Button>
                        ) : (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={isBusy}
                            onClick={() => {
                              setFreezeTarget(rule);
                              setFreezeDuration(60);
                              setFreezeReason("");
                            }}
                          >
                            <Snowflake className="h-3.5 w-3.5" />
                            Freeze
                          </Button>
                        )}
                      </div>

                      {canEditRules && (
                        <div className="flex items-center gap-1.5">
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={isBusy}
                            onClick={() => {
                              setEditingRule(rule);
                              setSlotInitialWindow(null);
                              setRuleDialogOpen(true);
                            }}
                          >
                            <Pencil className="h-3.5 w-3.5" />
                            Edit
                          </Button>
                          <Button
                            size="sm"
                            variant="outline"
                            className="text-destructive hover:text-destructive"
                            disabled={isBusy}
                            onClick={() => setDeletingRule(rule)}
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                            Delete
                          </Button>
                        </div>
                      )}
                    </div>
                  )}
                </CardContent>
              </Card>
            );
          })}
        </div>
      )}

      {/* Create / Edit Rule Dialog */}
      <TimeRuleDialog
        open={ruleDialogOpen}
        onOpenChange={(open) => {
          setRuleDialogOpen(open);
          if (!open) setSlotInitialWindow(null);
        }}
        binId={bin.id}
        binName={bin.name}
        subGroups={subGroups}
        members={members}
        editingRule={editingRule}
        initialWindow={slotInitialWindow}
        onSaved={() => load(true)}
      />

      {/* Quick Freeze Dialog */}
      <Dialog
        open={freezeTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setFreezeTarget(null);
            setFreezeReason("");
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Snowflake className="text-info-label h-5 w-5 shrink-0" />
              Freeze Playback — {freezeTarget?.name}
            </DialogTitle>
            <DialogDescription>
              Immediately pause active playback sessions matched by this rule and block new streams
              until the freeze ends or you click Unfreeze.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleSubmitFreeze} className="space-y-4">
            <div className="space-y-2">
              <Label className="text-xs">Freeze Duration</Label>
              <div className="grid gap-2">
                {FREEZE_PRESETS.map((preset) => {
                  const selected = freezeDuration === preset.durationMinutes;
                  return (
                    <button
                      key={preset.durationMinutes}
                      type="button"
                      onClick={() => setFreezeDuration(preset.durationMinutes)}
                      className={cn(
                        "flex items-center justify-between rounded-lg border px-3.5 py-2.5 text-start transition-colors",
                        selected
                          ? "border-primary bg-primary/10 text-foreground"
                          : "border-border bg-surface/60 hover:bg-surface-hover text-foreground",
                      )}
                    >
                      <span className="text-sm font-medium">{preset.label}</span>
                      <span className="text-muted-foreground text-xs">{preset.sublabel}</span>
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="space-y-2">
              <Label htmlFor="freeze-reason" className="text-xs">
                On-Screen Reason (optional)
              </Label>
              <Input
                id="freeze-reason"
                value={freezeReason}
                onChange={(e) => setFreezeReason(e.target.value)}
                placeholder="e.g. Break Time"
              />
              <div className="flex flex-wrap gap-1.5">
                {["Break Time", terms.schedule_closed, "Maintenance"].map((chip) => (
                  <button
                    key={chip}
                    type="button"
                    onClick={() => setFreezeReason(chip)}
                    className="border-border bg-secondary/60 text-muted-foreground hover:text-foreground hover:bg-secondary rounded-md border px-2 py-0.5 text-xs transition-colors"
                  >
                    {chip}
                  </button>
                ))}
              </div>
            </div>

            <DialogFooter className="flex-wrap">
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  setFreezeTarget(null);
                  setFreezeReason("");
                }}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={freezeBusy}>
                <Snowflake className="h-4 w-4" />
                {freezeBusy ? "Freezing..." : "Freeze Now"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Watch Log & Time Adjustment History Dialog */}
      <TimeRuleLogDialog
        open={logRule !== null}
        onOpenChange={(open) => !open && setLogRule(null)}
        binId={bin.id}
        rule={logRule}
        readOnly={!canOperateDayToDay}
        onRequestAdjust={(r) => openAdjustDialog(r, "add")}
      />

      {/* Reward / Adjust Time Reserve Dialog */}
      <Dialog
        open={rewardDialogOpen}
        onOpenChange={(open) => {
          setRewardDialogOpen(open);
          if (!open) setRewardNote("");
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Gift className="text-primary h-5 w-5 shrink-0" />
              {terms.reward} / Adjust {terms.time_bank}
            </DialogTitle>
            <DialogDescription>
              Deposit {terms.reward.toLowerCase()} minutes or deduct minutes from a{" "}
              {terms.group_singular} member&apos;s saved {terms.time_bank} balance.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleSubmitRewardAdjust} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="reward-member" className="text-xs">
                {terms.group_singular} Member
              </Label>
              <Select value={rewardUserId} onValueChange={setRewardUserId}>
                <SelectTrigger id="reward-member" className="w-full">
                  <SelectValue placeholder="Choose a member" />
                </SelectTrigger>
                <SelectContent>
                  {bankMembers.map((m) => (
                    <SelectItem key={m.user_id} value={String(m.user_id)}>
                      {m.username} ({formatMinutes(m.balance_minutes)} banked)
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div className="space-y-2">
              <Label className="text-xs">Quick Presets</Label>
              <div className="flex flex-wrap gap-1.5">
                {REWARD_BANK_PRESETS.map((preset) => {
                  const isSelected = parsedRewardMinutes === preset.minutes;
                  return (
                    <Button
                      key={preset.minutes}
                      type="button"
                      size="xs"
                      variant={
                        isSelected
                          ? preset.minutes < 0
                            ? "destructive"
                            : "default"
                          : "outline"
                      }
                      className="tabular-nums"
                      onClick={() => setRewardMinutes(String(preset.minutes))}
                    >
                      {preset.label}
                    </Button>
                  );
                })}
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="reward-minutes" className="text-xs">
                Minutes (positive to deposit, negative to deduct)
              </Label>
              <Input
                id="reward-minutes"
                type="number"
                min={-1440}
                max={1440}
                step={1}
                value={rewardMinutes}
                onChange={(e) => setRewardMinutes(e.target.value)}
                required
              />
              {selectedRewardMember && parsedRewardMinutes !== 0 && (() => {
                const cap = timeBank?.config.max_bank_balance_minutes ?? 0;
                const rawNext = selectedRewardMember.balance_minutes + parsedRewardMinutes;
                const clampedNext =
                  cap > 0 ? Math.min(cap, Math.max(0, rawNext)) : Math.max(0, rawNext);
                const hitCap = cap > 0 && rawNext > cap;
                return (
                  <div className="text-muted-foreground flex flex-wrap items-center gap-1.5 text-xs tabular-nums">
                    <Badge
                      variant={parsedRewardMinutes > 0 ? "success" : "dangerSoft"}
                      className="px-1.5 py-0 text-[0.65rem]"
                    >
                      {parsedRewardMinutes > 0
                        ? `Deposit +${formatMinutes(parsedRewardMinutes)}`
                        : `Deduct -${formatMinutes(Math.abs(parsedRewardMinutes))}`}
                    </Badge>
                    <span>
                      New balance: <strong className="text-foreground">{formatMinutes(clampedNext)}</strong>
                      {hitCap ? ` (capped at ${formatMinutes(cap)})` : ""}
                    </span>
                  </div>
                );
              })()}
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="reward-note" className="text-xs">
                Reason Note
              </Label>
              <Input
                id="reward-note"
                list="reward-note-suggestions"
                value={rewardNote}
                onChange={(e) => setRewardNote(e.target.value)}
                placeholder="Optional note (e.g. Watch bonus)"
                maxLength={200}
              />
              <datalist id="reward-note-suggestions">
                {rewardNoteSuggestions.datalist.map((note) => (
                  <option key={note} value={note} />
                ))}
              </datalist>
              {rewardNoteSuggestions.chips.length > 0 && (
                <div className="space-y-1 pt-0.5">
                  <span className="text-muted-foreground block text-[0.6875rem]">
                    {rewardNoteSuggestions.hasPresets && rewardNoteSuggestions.hasRecent
                      ? "Presets & Recent"
                      : rewardNoteSuggestions.hasPresets
                        ? "Presets"
                        : "Recent Notes"}
                  </span>
                  <div className="flex flex-wrap gap-1.5">
                    {rewardNoteSuggestions.chips.map((chip) => (
                      <button
                        key={chip}
                        type="button"
                        onClick={() => setRewardNote(chip)}
                        className="border-border bg-secondary/60 text-muted-foreground hover:text-foreground hover:bg-secondary rounded-md border px-2 py-0.5 text-xs transition-colors"
                      >
                        {chip}
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </div>

            <DialogFooter className="flex-wrap">
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  setRewardDialogOpen(false);
                  setRewardNote("");
                }}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                variant={parsedRewardMinutes < 0 ? "destructive" : "default"}
                disabled={rewardBusy || parsedRewardMinutes === 0 || !rewardUserId}
              >
                {rewardBusy
                  ? "Saving..."
                  : parsedRewardMinutes < 0
                    ? `Deduct ${formatMinutes(Math.abs(parsedRewardMinutes))}`
                    : `Deposit +${formatMinutes(Math.max(0, parsedRewardMinutes))}`}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Adjust Watch Time with Note Dialog */}
      <Dialog
        open={adjustTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setAdjustTarget(null);
            setAdjustNote("");
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <SlidersHorizontal className="text-primary h-5 w-5 shrink-0" />
              Adjust Watch Time — {adjustTarget?.name}
            </DialogTitle>
            <DialogDescription>
              Add bonus time or deduct time from today&apos;s watch limit with an optional note.
              Active viewers are notified on screen and the entry is recorded in the rule&apos;s
              adjustment log.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleSubmitCustomAdjust} className="space-y-4">
            <div className="grid grid-cols-2 gap-2">
              <button
                type="button"
                onClick={() => setAdjustDirection("add")}
                className={cn(
                  "flex items-center justify-center gap-2 rounded-lg border px-3 py-2.5 text-sm font-medium transition-colors",
                  adjustDirection === "add"
                    ? "border-success/50 bg-success/15 text-success-label"
                    : "border-border bg-surface/60 text-muted-foreground hover:text-foreground",
                )}
              >
                <PlusCircle className="h-4 w-4" />
                Add Bonus (+)
              </button>
              <button
                type="button"
                onClick={() => setAdjustDirection("remove")}
                className={cn(
                  "flex items-center justify-center gap-2 rounded-lg border px-3 py-2.5 text-sm font-medium transition-colors",
                  adjustDirection === "remove"
                    ? "border-destructive/50 bg-destructive/15 text-destructive"
                    : "border-border bg-surface/60 text-muted-foreground hover:text-foreground",
                )}
              >
                <MinusCircle className="h-4 w-4" />
                Remove Time (-)
              </button>
            </div>

            <div className="space-y-2">
              <Label className="text-xs">Quick Presets</Label>
              <div className="flex flex-wrap gap-1.5">
                {ADJUST_PRESETS.map((p) => {
                  const selected =
                    (Number.parseInt(adjustHours, 10) || 0) * 60 +
                      (Number.parseInt(adjustMins, 10) || 0) ===
                    p.minutes;
                  return (
                    <Button
                      key={p.minutes}
                      type="button"
                      size="xs"
                      variant={selected ? "default" : "outline"}
                      className="tabular-nums"
                      onClick={() => {
                        setAdjustHours(String(Math.floor(p.minutes / 60)));
                        setAdjustMins(String(p.minutes % 60));
                      }}
                    >
                      {adjustDirection === "add" ? "+" : "-"}
                      {p.label}
                    </Button>
                  );
                })}
              </div>
            </div>

            <div className="grid grid-cols-2 gap-3">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="adj-hours" className="text-xs">
                  Hours
                </Label>
                <Input
                  id="adj-hours"
                  type="number"
                  min={0}
                  max={24}
                  value={adjustHours}
                  onChange={(e) => setAdjustHours(e.target.value)}
                />
              </div>
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="adj-mins" className="text-xs">
                  Minutes
                </Label>
                <Input
                  id="adj-mins"
                  type="number"
                  min={0}
                  max={59}
                  value={adjustMins}
                  onChange={(e) => setAdjustMins(e.target.value)}
                />
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="adj-note" className="text-xs">
                Note / Reason (optional)
              </Label>
              <Input
                id="adj-note"
                list="adjust-note-suggestions"
                value={adjustNote}
                onChange={(e) => setAdjustNote(e.target.value)}
                placeholder={
                  adjustDirection === "add"
                    ? "Optional note (e.g. Watch bonus)"
                    : `Optional note (e.g. Past ${terms.schedule_closed.toLowerCase()})`
                }
                maxLength={200}
              />
              <datalist id="adjust-note-suggestions">
                {adjustNoteSuggestions.datalist.map((note) => (
                  <option key={note} value={note} />
                ))}
              </datalist>
              {adjustNoteSuggestions.chips.length > 0 && (
                <div className="space-y-1 pt-0.5">
                  <span className="text-muted-foreground block text-[0.6875rem]">
                    {adjustNoteSuggestions.hasPresets && adjustNoteSuggestions.hasRecent
                      ? "Presets & Recent"
                      : adjustNoteSuggestions.hasPresets
                        ? "Presets"
                        : "Recent Notes"}
                  </span>
                  <div className="flex flex-wrap gap-1.5">
                    {adjustNoteSuggestions.chips.map((chip) => (
                      <button
                        key={chip}
                        type="button"
                        onClick={() => setAdjustNote(chip)}
                        className="border-border bg-secondary/60 text-muted-foreground hover:text-foreground hover:bg-secondary rounded-md border px-2 py-0.5 text-xs transition-colors"
                      >
                        {chip}
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </div>

            <DialogFooter className="flex-wrap">
              <Button
                type="button"
                variant="outline"
                onClick={() => {
                  setAdjustTarget(null);
                  setAdjustNote("");
                }}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                variant={adjustDirection === "remove" ? "destructive" : "default"}
                disabled={adjustBusy}
              >
                {adjustBusy
                  ? "Applying..."
                  : adjustDirection === "add"
                    ? "Add Bonus Time"
                    : "Remove Time"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Simple Family Routine Dialog (HH-02) */}
      <SimpleRoutineDialog
        open={routineDialogOpen}
        onOpenChange={(open) => {
          setRoutineDialogOpen(open);
          if (!open) setEditingRoutine(null);
        }}
        binId={bin.id}
        members={members}
        editingRoutine={editingRoutine}
        defaultTimezone={rules[0]?.timezone}
        onSaved={async () => {
          await Promise.all([load(true), onRefreshOverview?.()]);
        }}
      />

      <RoutineExceptionDialog
        open={routineExceptionDialogOpen}
        onOpenChange={setRoutineExceptionDialogOpen}
        binId={bin.id}
        defaultTimezone={rules[0]?.timezone}
        onSaved={async () => {
          await Promise.all([load(true), onRefreshOverview?.()]);
        }}
      />

      {/* Delete Schedule Confirm Dialog */}
      <ConfirmActionDialog
        open={deletingRoutine !== null}
        onOpenChange={(open) => !open && setDeletingRoutine(null)}
        title={`Delete schedule "${deletingRoutine?.name ?? ""}"?`}
        description="This removes only the time rules created by this schedule. Any custom or manually created rules stay untouched."
        confirmLabel="Delete Schedule"
        busy={deleteRoutineBusy}
        onConfirm={async () => {
          if (!deletingRoutine) return;
          setDeleteRoutineBusy(true);
          try {
            await api.deleteFamilyRoutine(bin.id, deletingRoutine.id);
            toast.success(`Deleted schedule "${deletingRoutine.name}".`);
            setDeletingRoutine(null);
            await Promise.all([load(true), onRefreshOverview?.()]);
          } catch (err) {
            toast.error(getErrorMessage(err, "Failed to delete schedule."));
          } finally {
            setDeleteRoutineBusy(false);
          }
        }}
      />

      {/* Delete Rule Confirm Dialog */}
      <ConfirmActionDialog
        open={deletingRule !== null}
        onOpenChange={(open) => !open && setDeletingRule(null)}
        title={`Delete time rule "${deletingRule?.name ?? ""}"?`}
        description="This immediately removes the schedule and watch-time limits for this rule. Active streams will no longer be paused by it."
        confirmLabel="Delete Rule"
        busy={deleteBusy}
        onConfirm={handleConfirmDelete}
      />
    </div>
  );
}
