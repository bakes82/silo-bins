import {
  AlertCircle,
  Bell,
  Boxes,
  Check,
  Clock,
  Globe,
  Info,
  Layers,
  Loader2,
  Monitor,
  Moon,
  OctagonX,
  Plus,
  ShieldCheck,
  Smartphone,
  Sparkles,
  Timer,
  Trash2,
  Tv,
  User,
  Users,
  X,
  Zap,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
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
import { Switch } from "@/components/ui/switch";
import { WizardFooter, WizardStepper, type WizardStepDef } from "@/components/ui/wizard";
import { formatMinutes } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  AccessGroup,
  BinDeviceRecord,
  BinMemberView,
  DeviceCategory,
  DeviceFilterMode,
  ScheduleWindow,
  TimeRuleInput,
  TimeRuleScopeKind,
  TimeRuleStatus,
  UserProfile,
} from "@/types";

interface TimeRuleDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  binName: string;
  subGroups: AccessGroup[];
  members: BinMemberView[];
  editingRule: TimeRuleStatus | null;
  initialWindow?: ScheduleWindow | null;
  onSaved: () => Promise<void> | void;
}

const TIME_RULE_STEPS: ReadonlyArray<WizardStepDef> = [
  {
    id: "who-what",
    title: "Who & What",
    subtitle: "Name the rule, pick who it covers, and choose how it enforces.",
  },
  {
    id: "devices",
    title: "Devices",
    subtitle: "Apply to every screen or limit specifically to tablets, phones, or TVs.",
  },
  {
    id: "schedule-limits",
    title: "Schedule & Limits",
    subtitle: "Set allowed viewing hours and daily, weekend, or weekly budgets.",
  },
  {
    id: "warnings-review",
    title: "Warnings & Review",
    subtitle: "Configure gentle countdown notices and review your rule before saving.",
  },
];

const DAY_PILLS = [
  { day: 0, label: "Sun" },
  { day: 1, label: "Mon" },
  { day: 2, label: "Tue" },
  { day: 3, label: "Wed" },
  { day: 4, label: "Thu" },
  { day: 5, label: "Fri" },
  { day: 6, label: "Sat" },
] as const;

const WARN_MILESTONE_OPTIONS = [30, 15, 10, 5, 1] as const;
const GRACE_OPTIONS = [0, 10, 15, 20, 30] as const;

const COMMON_TIMEZONES = [
  "UTC",
  "America/New_York",
  "America/Chicago",
  "America/Denver",
  "America/Los_Angeles",
  "America/Anchorage",
  "Pacific/Honolulu",
  "America/Toronto",
  "America/Vancouver",
  "America/Sao_Paulo",
  "Europe/London",
  "Europe/Dublin",
  "Europe/Paris",
  "Europe/Berlin",
  "Europe/Amsterdam",
  "Europe/Madrid",
  "Europe/Rome",
  "Europe/Stockholm",
  "Asia/Dubai",
  "Asia/Kolkata",
  "Asia/Singapore",
  "Asia/Tokyo",
  "Asia/Seoul",
  "Australia/Sydney",
  "Australia/Melbourne",
  "Pacific/Auckland",
];

interface RulePreset {
  id: string;
  name: string;
  summary: string;
  windows: ScheduleWindow[];
  dailyLimit: number;
  weekendLimit: number;
  weeklyLimit: number;
  warnMilestones: number[];
  graceMinutes: number;
  enforcementMode: "stop_all" | "transcode_only";
  deviceFilterMode?: DeviceFilterMode;
  deviceCategories?: DeviceCategory[];
}

const QUICK_PRESETS: RulePreset[] = [
  {
    id: "kids-school-nights",
    name: "Weeknight Curfew",
    summary: "Sun–Thu 07:00–20:30, Fri–Sat 07:00–22:30 · 2h/3h · 15m grace",
    windows: [
      { days: [0, 1, 2, 3, 4], start_time: "07:00", end_time: "20:30" },
      { days: [5, 6], start_time: "07:00", end_time: "22:30" },
    ],
    dailyLimit: 120,
    weekendLimit: 180,
    weeklyLimit: 0,
    warnMilestones: [15, 5, 1],
    graceMinutes: 15,
    enforcementMode: "stop_all",
  },
  {
    id: "weekend-screen-cap",
    name: "Weekend Screen Cap",
    summary: "24/7 schedule · 2h weekdays, 3h Sat–Sun · 12h/week · 15m grace",
    windows: [],
    dailyLimit: 120,
    weekendLimit: 180,
    weeklyLimit: 720,
    warnMilestones: [15, 5, 1],
    graceMinutes: 15,
    enforcementMode: "stop_all",
  },
  {
    id: "bedroom-tablet-curfew",
    name: "Mobile & Tablet Curfew",
    summary: "Phones & Tablets only · 07:00–20:00 daily · 15m grace",
    windows: [{ days: [0, 1, 2, 3, 4, 5, 6], start_time: "07:00", end_time: "20:00" }],
    dailyLimit: 0,
    weekendLimit: 0,
    weeklyLimit: 0,
    warnMilestones: [15, 5, 1],
    graceMinutes: 15,
    enforcementMode: "stop_all",
    deviceFilterMode: "include",
    deviceCategories: ["mobile_tablet"],
  },
  {
    id: "daily-2h-cap",
    name: "Daily 2h Cap",
    summary: "24/7 schedule · 2h/day · warn 15/5/1m",
    windows: [],
    dailyLimit: 120,
    weekendLimit: 0,
    weeklyLimit: 0,
    warnMilestones: [15, 5, 1],
    graceMinutes: 0,
    enforcementMode: "stop_all",
  },
  {
    id: "peak-hour-curfew",
    name: "Peak-Hour Curfew",
    summary: "No playback 19:00–23:00 daily · warn 15/5/1m",
    windows: [
      { days: [0, 1, 2, 3, 4, 5, 6], start_time: "00:00", end_time: "19:00" },
      { days: [0, 1, 2, 3, 4, 5, 6], start_time: "23:00", end_time: "23:59" },
    ],
    dailyLimit: 0,
    weekendLimit: 0,
    weeklyLimit: 0,
    warnMilestones: [15, 5, 1],
    graceMinutes: 0,
    enforcementMode: "stop_all",
  },
  {
    id: "peak-hour-direct-play",
    name: "Peak-Hour Direct Play Only",
    summary: "Transcoding paused 19:00–23:00 daily · Direct Play unaffected · 15m grace",
    windows: [
      { days: [0, 1, 2, 3, 4, 5, 6], start_time: "00:00", end_time: "19:00" },
      { days: [0, 1, 2, 3, 4, 5, 6], start_time: "23:00", end_time: "23:59" },
    ],
    dailyLimit: 0,
    weekendLimit: 0,
    weeklyLimit: 0,
    warnMilestones: [15, 5, 1],
    graceMinutes: 15,
    enforcementMode: "transcode_only",
  },
];

const PRESET_NAMES = new Set(QUICK_PRESETS.map((p) => p.name));

const DEVICE_CATEGORY_OPTIONS: ReadonlyArray<{
  value: DeviceCategory;
  label: string;
  hint: string;
  icon: typeof Smartphone;
}> = [
  {
    value: "mobile_tablet",
    label: "Phones & Tablets",
    hint: "iPhone, iPad, Android phones & tablets",
    icon: Smartphone,
  },
  {
    value: "tv_living_room",
    label: "TVs & Consoles",
    hint: "Apple TV, Roku, Fire TV, Smart TVs & consoles",
    icon: Tv,
  },
  {
    value: "web",
    label: "Web Browsers",
    hint: "Chrome, Safari, Firefox, Edge",
    icon: Globe,
  },
  {
    value: "desktop",
    label: "Desktop Apps",
    hint: "macOS, Windows, Linux desktop players",
    icon: Monitor,
  },
];

interface DeviceFilterPreset {
  id: string;
  label: string;
  mode: DeviceFilterMode;
  categories: DeviceCategory[];
}

const DEVICE_FILTER_PRESETS: readonly DeviceFilterPreset[] = [
  {
    id: "all",
    label: "All Devices",
    mode: "any",
    categories: [],
  },
  {
    id: "mobile_only",
    label: "Phones & Tablets only",
    mode: "include",
    categories: ["mobile_tablet"],
  },
  {
    id: "tv_only",
    label: "TVs & Consoles only",
    mode: "include",
    categories: ["tv_living_room"],
  },
  {
    id: "allow_tv",
    label: "Allow TVs & Consoles",
    mode: "exclude",
    categories: ["tv_living_room"],
  },
];

function deviceCategoryShortLabel(cat: string | undefined): string {
  switch ((cat ?? "").trim().toLowerCase()) {
    case "mobile_tablet":
      return "Phone/Tablet";
    case "tv_living_room":
      return "TV";
    case "web":
      return "Web";
    case "desktop":
      return "Desktop";
    default:
      return "";
  }
}

function mergeUniquePatterns(existing: string[], additions: string[]): string[] {
  const next = [...existing];
  for (const raw of additions) {
    const trimmed = raw.trim();
    if (!trimmed) continue;
    const lower = trimmed.toLowerCase();
    if (!next.some((item) => item.toLowerCase() === lower)) {
      next.push(trimmed);
    }
  }
  return next;
}

function detectBrowserTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

function formatScheduleWindow(win: ScheduleWindow): string {
  const sorted = [...(win.days ?? [])].sort((a, b) => a - b);
  const key = sorted.join(",");
  let dayLabel = "";
  if (key === "0,1,2,3,4,5,6") dayLabel = "Every day";
  else if (key === "0,1,2,3,4") dayLabel = "Sun–Thu";
  else if (key === "1,2,3,4,5") dayLabel = "Mon–Fri";
  else if (key === "5,6") dayLabel = "Fri–Sat";
  else if (key === "0,6") dayLabel = "Sat–Sun";
  else {
    dayLabel = sorted
      .map((d) => DAY_PILLS.find((p) => p.day === d)?.label ?? String(d))
      .join(", ");
  }
  return `${dayLabel} · ${win.start_time}–${win.end_time}`;
}

interface DurationBudgetInputProps {
  idPrefix: string;
  label: string;
  totalMinutes: number;
  maxMinutes: number;
  emptyLabel: string;
  activeFormatter: (minutes: number) => string;
  quickOptions: ReadonlyArray<{ label: string; minutes: number }>;
  onChange: (nextMinutes: number) => void;
}

function DurationBudgetInput({
  idPrefix,
  label,
  totalMinutes,
  maxMinutes,
  emptyLabel,
  activeFormatter,
  quickOptions,
  onChange,
}: DurationBudgetInputProps) {
  const safeTotal = Math.max(0, Math.min(maxMinutes, Math.floor(totalMinutes)));
  const hours = Math.floor(safeTotal / 60);
  const minutes = safeTotal % 60;
  const maxHours = Math.floor(maxMinutes / 60);

  function updateHours(raw: string) {
    const parsed = raw.trim() === "" ? 0 : Math.max(0, Number.parseInt(raw, 10) || 0);
    const next = Math.min(maxMinutes, parsed * 60 + minutes);
    onChange(next);
  }

  function updateMinutes(raw: string) {
    const parsed = raw.trim() === "" ? 0 : Math.max(0, Number.parseInt(raw, 10) || 0);
    const next = Math.min(maxMinutes, hours * 60 + parsed);
    onChange(next);
  }

  return (
    <div className="border-border/80 bg-background/60 flex flex-col gap-2.5 rounded-xl border p-3.5">
      <div className="flex items-center justify-between gap-2">
        <Label htmlFor={`${idPrefix}-hours`} className="text-xs font-semibold">
          {label}
        </Label>
        <span className="text-muted-foreground text-[0.7rem] tabular-nums">
          {safeTotal > 0 ? activeFormatter(safeTotal) : emptyLabel}
        </span>
      </div>

      <div className="grid grid-cols-2 gap-2">
        <div className="flex flex-col gap-1">
          <Label
            htmlFor={`${idPrefix}-hours`}
            className="text-muted-foreground text-[0.68rem] font-normal"
          >
            Hours
          </Label>
          <Input
            id={`${idPrefix}-hours`}
            type="number"
            min={0}
            max={maxHours}
            value={hours === 0 ? "" : String(hours)}
            placeholder="0"
            onChange={(e) => updateHours(e.target.value)}
            className="h-8 tabular-nums"
          />
        </div>
        <div className="flex flex-col gap-1">
          <Label
            htmlFor={`${idPrefix}-mins`}
            className="text-muted-foreground text-[0.68rem] font-normal"
          >
            Minutes
          </Label>
          <Input
            id={`${idPrefix}-mins`}
            type="number"
            min={0}
            max={59}
            value={minutes === 0 ? "" : String(minutes)}
            placeholder="0"
            onChange={(e) => updateMinutes(e.target.value)}
            className="h-8 tabular-nums"
          />
        </div>
      </div>

      <div className="flex flex-wrap gap-1">
        {quickOptions.map((opt) => {
          const active = safeTotal === opt.minutes;
          return (
            <button
              key={`${idPrefix}-${opt.minutes}`}
              type="button"
              onClick={() => onChange(opt.minutes)}
              className={cn(
                "rounded-md border px-2 py-0.5 text-[0.68rem] font-medium tabular-nums transition-colors",
                active
                  ? "border-primary/50 bg-primary/15 text-primary"
                  : "border-border bg-surface/60 text-muted-foreground hover:bg-accent hover:text-foreground",
              )}
            >
              {opt.label}
            </button>
          );
        })}
      </div>
    </div>
  );
}

export function TimeRuleDialog({
  open,
  onOpenChange,
  binId,
  binName,
  subGroups,
  members,
  editingRule,
  initialWindow,
  onSaved,
}: TimeRuleDialogProps) {
  const { terms } = useTerms();
  const isEdit = Boolean(editingRule);
  const browserTz = useMemo(() => detectBrowserTimezone(), []);
  const prevOpenRef = useRef(false);
  const bodyRef = useRef<HTMLDivElement | null>(null);

  // Wizard progression
  const [currentStep, setCurrentStep] = useState(0);
  const [maxReachedStep, setMaxReachedStep] = useState(0);

  // Step 1: Who & What
  const [name, setName] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [enforcementMode, setEnforcementMode] = useState<"stop_all" | "transcode_only">(
    "stop_all",
  );
  const [scopeKind, setScopeKind] = useState<TimeRuleScopeKind>("bin");
  const [targetGroupId, setTargetGroupId] = useState("");
  const [targetUserId, setTargetUserId] = useState("");
  const [targetProfileId, setTargetProfileId] = useState("");
  const [profiles, setProfiles] = useState<UserProfile[]>([]);
  const [loadingProfiles, setLoadingProfiles] = useState(false);
  const [activePresetId, setActivePresetId] = useState<string | null>(null);

  // Step 2: Devices
  const [deviceFilterMode, setDeviceFilterMode] = useState<DeviceFilterMode>("any");
  const [deviceCategories, setDeviceCategories] = useState<DeviceCategory[]>([]);
  const [devicePatterns, setDevicePatterns] = useState<string[]>([]);
  const [devicePatternDraft, setDevicePatternDraft] = useState("");
  const [quickPickValue, setQuickPickValue] = useState("");
  const [knownDevices, setKnownDevices] = useState<BinDeviceRecord[]>([]);
  const [loadingDevices, setLoadingDevices] = useState(false);

  // Step 3: Schedule & Limits
  const [timezone, setTimezone] = useState(browserTz);
  const [windows, setWindows] = useState<ScheduleWindow[]>([]);
  const [dailyLimitMinutes, setDailyLimitMinutes] = useState(120);
  const [weekendLimitMinutes, setWeekendLimitMinutes] = useState(0);
  const [weeklyLimitMinutes, setWeeklyLimitMinutes] = useState(0);

  // Step 4: Warnings & Review
  const [warnMilestones, setWarnMilestones] = useState<number[]>([15, 5, 1]);
  const [graceMinutes, setGraceMinutes] = useState<number>(15);

  const [saving, setSaving] = useState(false);

  const timezoneOptions = useMemo(() => {
    const set = new Set<string>(COMMON_TIMEZONES);
    if (browserTz) set.add(browserTz);
    if (editingRule?.timezone) set.add(editingRule.timezone);
    if (timezone) set.add(timezone);
    const list = Array.from(set);
    return list.sort((a, b) => {
      if (a === browserTz) return -1;
      if (b === browserTz) return 1;
      if (a === "UTC") return -1;
      if (b === "UTC") return 1;
      return a.localeCompare(b);
    });
  }, [browserTz, editingRule?.timezone, timezone]);

  // Reset form strictly when transitioning open: false -> true so background polling never wipes edits
  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    prevOpenRef.current = open;
    if (!open || wasOpen) return;

    setCurrentStep(0);
    setMaxReachedStep(0);
    setActivePresetId(null);

    if (editingRule) {
      setName(editingRule.name);
      setEnabled(editingRule.enabled);
      setEnforcementMode(
        editingRule.enforcement_mode === "transcode_only" ? "transcode_only" : "stop_all",
      );
      setScopeKind(editingRule.scope_kind || "bin");
      setTargetGroupId(
        editingRule.target_group_id ? String(editingRule.target_group_id) : (subGroups[0]?.id ?? ""),
      );
      setTargetUserId(
        editingRule.target_user_id ? String(editingRule.target_user_id) : (members[0]?.id ?? ""),
      );
      setTargetProfileId(editingRule.target_profile_id || "");
      setTimezone(editingRule.timezone || browserTz);
      setWindows(
        (editingRule.allowed_windows ?? []).map((w) => ({
          days: [...(w.days ?? [])],
          start_time: w.start_time || "07:00",
          end_time: w.end_time || "20:30",
        })),
      );
      setDailyLimitMinutes(Math.max(0, editingRule.daily_limit_minutes ?? 0));
      setWeekendLimitMinutes(Math.max(0, editingRule.weekend_limit_minutes ?? 0));
      setWeeklyLimitMinutes(Math.max(0, editingRule.weekly_limit_minutes ?? 0));
      setWarnMilestones([...(editingRule.warn_milestones_minutes ?? [])]);
      setGraceMinutes(editingRule.finish_episode_grace_minutes ?? 0);
      const nextFilterMode: DeviceFilterMode =
        editingRule.device_filter_mode === "include" ||
        editingRule.device_filter_mode === "exclude"
          ? editingRule.device_filter_mode
          : "any";
      setDeviceFilterMode(nextFilterMode);
      setDeviceCategories([...(editingRule.device_categories ?? [])]);
      setDevicePatterns([...(editingRule.device_patterns ?? [])]);
      setDevicePatternDraft("");
      setQuickPickValue("");
    } else {
      setName("");
      setEnabled(true);
      setEnforcementMode("stop_all");
      setScopeKind("bin");
      setTargetGroupId(subGroups[0]?.id ?? "");
      setTargetUserId(members[0]?.id ?? "");
      setTargetProfileId("");
      setTimezone(browserTz);
      setWindows(
        initialWindow
          ? [
              {
                days: [...(initialWindow.days ?? [0, 1, 2, 3, 4, 5, 6])],
                start_time: initialWindow.start_time || "07:00",
                end_time: initialWindow.end_time || "20:30",
              },
            ]
          : [],
      );
      setDailyLimitMinutes(initialWindow ? 0 : 120);
      setWeekendLimitMinutes(0);
      setWeeklyLimitMinutes(0);
      setWarnMilestones([15, 5, 1]);
      setGraceMinutes(15);
      setDeviceFilterMode("any");
      setDeviceCategories([]);
      setDevicePatterns([]);
      setDevicePatternDraft("");
      setQuickPickValue("");
    }
  }, [open, editingRule, initialWindow, subGroups, members, browserTz]);

  // Scroll modal body to top smoothly whenever the active wizard step changes
  useEffect(() => {
    if (!open) return;
    bodyRef.current?.scrollTo({ top: 0, behavior: "auto" });
  }, [currentStep, open]);

  // Opportunistically load known Bin devices when the dialog opens for friendly quick-picking
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setLoadingDevices(true);
    api
      .listBinDevices(binId)
      .then((res) => {
        if (!cancelled) {
          setKnownDevices(res?.items ?? []);
        }
      })
      .catch(() => {
        if (!cancelled) setKnownDevices([]);
      })
      .finally(() => {
        if (!cancelled) setLoadingDevices(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, binId]);

  const knownDeviceOptions = useMemo(() => {
    const sorted = [...knownDevices].sort((a, b) => {
      const aNick = a.nickname?.trim() ? 1 : 0;
      const bNick = b.nickname?.trim() ? 1 : 0;
      if (aNick !== bNick) return bNick - aNick;
      return (a.nickname || a.raw_name || "").localeCompare(b.nickname || b.raw_name || "");
    });
    const seen = new Set<string>();
    const options: Array<{
      pattern: string;
      primaryLabel: string;
      metaLabel: string;
    }> = [];
    for (const dev of sorted) {
      const nick = dev.nickname?.trim() || "";
      const raw = dev.raw_name?.trim() || dev.client_name?.trim() || "";
      const pattern = nick || raw;
      if (!pattern) continue;
      const key = pattern.toLowerCase();
      if (seen.has(key)) continue;
      seen.add(key);

      const metaParts: string[] = [];
      if (nick && raw && nick.toLowerCase() !== raw.toLowerCase()) {
        metaParts.push(raw);
      }
      if (dev.username) metaParts.push(dev.username);
      const catShort = deviceCategoryShortLabel(dev.category);
      if (catShort) metaParts.push(catShort);

      options.push({
        pattern,
        primaryLabel: pattern,
        metaLabel: metaParts.join(" · "),
      });
    }
    return options;
  }, [knownDevices]);

  // Dynamically load member profiles when Household Profile scope is selected
  useEffect(() => {
    if (!open || scopeKind !== "profile" || !targetUserId) {
      setProfiles([]);
      setLoadingProfiles(false);
      return;
    }

    let cancelled = false;
    setLoadingProfiles(true);
    api
      .listMemberProfiles(binId, targetUserId)
      .then((items) => {
        if (cancelled) return;
        setProfiles(items);
        setTargetProfileId((prev) => {
          if (prev && items.some((p) => p.id === prev)) return prev;
          const preferred = items.find((p) => p.is_child) ?? items[0];
          return preferred?.id ?? "";
        });
      })
      .catch((err) => {
        if (!cancelled) {
          setProfiles([]);
          toast.error(getErrorMessage(err, "Failed to load member profiles."));
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingProfiles(false);
      });

    return () => {
      cancelled = true;
    };
  }, [open, scopeKind, targetUserId, binId]);

  function applyPreset(preset: RulePreset) {
    if (!name.trim() || PRESET_NAMES.has(name.trim())) {
      setName(preset.name);
    }
    setWindows(
      preset.windows.map((w) => ({
        days: [...w.days],
        start_time: w.start_time,
        end_time: w.end_time,
      })),
    );
    setDailyLimitMinutes(preset.dailyLimit);
    setWeekendLimitMinutes(preset.weekendLimit);
    setWeeklyLimitMinutes(preset.weeklyLimit);
    setWarnMilestones([...preset.warnMilestones]);
    setGraceMinutes(preset.graceMinutes);
    setEnforcementMode(preset.enforcementMode);
    if (preset.deviceFilterMode) {
      setDeviceFilterMode(preset.deviceFilterMode);
      setDeviceCategories([...(preset.deviceCategories ?? [])]);
      setDevicePatterns([]);
      setDevicePatternDraft("");
    } else {
      setDeviceFilterMode("any");
      setDeviceCategories([]);
      setDevicePatterns([]);
      setDevicePatternDraft("");
    }
    setActivePresetId(preset.id);
  }

  function addWindow() {
    setActivePresetId(null);
    setWindows((prev) => {
      if (prev.length === 0) {
        return [{ days: [0, 1, 2, 3, 4], start_time: "07:00", end_time: "20:30" }];
      }
      if (prev.length === 1) {
        return [...prev, { days: [5, 6], start_time: "07:00", end_time: "22:30" }];
      }
      return [...prev, { days: [0, 1, 2, 3, 4, 5, 6], start_time: "07:00", end_time: "21:00" }];
    });
  }

  function removeWindow(index: number) {
    setActivePresetId(null);
    setWindows((prev) => prev.filter((_, idx) => idx !== index));
  }

  function toggleWindowDay(index: number, day: number) {
    setActivePresetId(null);
    setWindows((prev) =>
      prev.map((w, idx) => {
        if (idx !== index) return w;
        const exists = w.days.includes(day);
        const nextDays = exists
          ? w.days.filter((d) => d !== day)
          : [...w.days, day].sort((a, b) => a - b);
        return { ...w, days: nextDays };
      }),
    );
  }

  function setWindowDays(index: number, days: number[]) {
    setActivePresetId(null);
    setWindows((prev) => prev.map((w, idx) => (idx === index ? { ...w, days: [...days] } : w)));
  }

  function updateWindowTime(index: number, field: "start_time" | "end_time", value: string) {
    setActivePresetId(null);
    setWindows((prev) => prev.map((w, idx) => (idx === index ? { ...w, [field]: value } : w)));
  }

  function toggleMilestone(mins: number) {
    setActivePresetId(null);
    setWarnMilestones((prev) => {
      const next = prev.includes(mins) ? prev.filter((m) => m !== mins) : [...prev, mins];
      return next.sort((a, b) => b - a);
    });
  }

  function applyDevicePreset(preset: DeviceFilterPreset) {
    setActivePresetId(null);
    setDeviceFilterMode(preset.mode);
    setDeviceCategories([...preset.categories]);
    setDevicePatterns([]);
    setDevicePatternDraft("");
    setQuickPickValue("");
  }

  function toggleDeviceCategory(cat: DeviceCategory, checked: boolean) {
    setActivePresetId(null);
    setDeviceCategories((prev) => {
      if (checked) {
        return prev.includes(cat) ? prev : [...prev, cat];
      }
      return prev.filter((c) => c !== cat);
    });
  }

  function addDevicePattern(raw: string) {
    const trimmed = raw.trim();
    if (!trimmed) return;
    setActivePresetId(null);
    setDevicePatterns((prev) => mergeUniquePatterns(prev, [trimmed]));
    setDevicePatternDraft("");
  }

  function removeDevicePattern(pattern: string) {
    setActivePresetId(null);
    const lower = pattern.toLowerCase();
    setDevicePatterns((prev) => prev.filter((item) => item.toLowerCase() !== lower));
  }

  // Resolved effective patterns including any uncommitted draft
  const effectivePatterns = useMemo(
    () =>
      devicePatternDraft.trim()
        ? mergeUniquePatterns(devicePatterns, [devicePatternDraft.trim()])
        : devicePatterns,
    [devicePatterns, devicePatternDraft],
  );

  const deviceFilterPreview = useMemo(() => {
    if (deviceFilterMode === "any") return null;
    const catLabels = deviceCategories
      .map((c) => DEVICE_CATEGORY_OPTIONS.find((opt) => opt.value === c)?.label ?? c)
      .filter(Boolean);
    const patLabels = effectivePatterns.map((p) => `"${p}"`);
    const parts = [...catLabels, ...patLabels];
    if (parts.length === 0) return null;
    const joined = parts.join(", ");
    if (deviceFilterMode === "include") {
      return `Applies only to ${joined}. All other devices remain unaffected.`;
    }
    return `Applies to all devices EXCEPT ${joined}. Matching devices bypass this rule.`;
  }, [deviceFilterMode, deviceCategories, effectivePatterns]);

  // Per-step validation helpers
  const step1Error = useMemo(() => {
    if (!name.trim()) return "Enter a rule name to continue.";
    if (scopeKind === "sub_group" && !targetGroupId) {
      return `Select a ${terms.subgroup_singular} target for this rule.`;
    }
    if (scopeKind === "user" && !targetUserId) {
      return `Select a ${terms.group_singular} member target for this rule.`;
    }
    if (scopeKind === "profile") {
      if (loadingProfiles) return "Loading member profiles...";
      if (!targetUserId || !targetProfileId) {
        return `Select both a ${terms.group_singular} member and a profile.`;
      }
    }
    return null;
  }, [
    name,
    scopeKind,
    targetGroupId,
    targetUserId,
    targetProfileId,
    loadingProfiles,
    terms.group_singular,
    terms.subgroup_singular,
  ]);

  const step2Error = useMemo(() => {
    if (
      deviceFilterMode !== "any" &&
      deviceCategories.length === 0 &&
      effectivePatterns.length === 0
    ) {
      return "Select at least one device category or add a specific device match.";
    }
    return null;
  }, [deviceFilterMode, deviceCategories, effectivePatterns]);

  const step3Error = useMemo(() => {
    for (let i = 0; i < windows.length; i++) {
      const w = windows[i];
      if (!w.days || w.days.length === 0) {
        return `Viewing window #${i + 1} needs at least one day selected.`;
      }
      if (!w.start_time || !w.end_time) {
        return `Viewing window #${i + 1} needs both start and end times.`;
      }
      if (w.start_time === w.end_time) {
        return `Viewing window #${i + 1} start and end time cannot be the same (${w.start_time}).`;
      }
    }
    return null;
  }, [windows]);

  const currentStepError = useMemo(() => {
    if (currentStep === 0) return step1Error;
    if (currentStep === 1) return step2Error;
    if (currentStep === 2) return step3Error;
    return step1Error || step2Error || step3Error;
  }, [currentStep, step1Error, step2Error, step3Error]);

  const canAdvanceCurrentStep = currentStepError === null;

  function flushDevicePatternDraft(): string[] {
    if (deviceFilterMode === "any") return [];
    if (!devicePatternDraft.trim()) return [...devicePatterns];
    const merged = mergeUniquePatterns(devicePatterns, [devicePatternDraft.trim()]);
    setDevicePatterns(merged);
    setDevicePatternDraft("");
    return merged;
  }

  function handleNext() {
    if (currentStep === 0 && step1Error) {
      toast.error(step1Error);
      return;
    }
    if (currentStep === 1) {
      flushDevicePatternDraft();
      if (step2Error) {
        toast.error(step2Error);
        return;
      }
    }
    if (currentStep === 2 && step3Error) {
      toast.error(step3Error);
      return;
    }
    const nextStep = Math.min(TIME_RULE_STEPS.length - 1, currentStep + 1);
    setCurrentStep(nextStep);
    setMaxReachedStep((prev) => Math.max(prev, nextStep));
  }

  function handleBack() {
    if (currentStep === 1) {
      flushDevicePatternDraft();
    }
    setCurrentStep((prev) => Math.max(0, prev - 1));
  }

  function handleSelectStep(idx: number) {
    if (idx === currentStep) return;
    if (currentStep === 1) {
      flushDevicePatternDraft();
    }
    // In Create mode, still validate current step when advancing forward via stepper pills
    if (!isEdit && idx > currentStep) {
      if (currentStep === 0 && step1Error) {
        toast.error(step1Error);
        return;
      }
      if (currentStep === 1 && step2Error) {
        toast.error(step2Error);
        return;
      }
      if (currentStep === 2 && step3Error) {
        toast.error(step3Error);
        return;
      }
    }
    setCurrentStep(idx);
    setMaxReachedStep((prev) => Math.max(prev, idx));
  }

  // Plain-English summaries for Step 4 Review Card
  const scopeSummaryLabel = useMemo(() => {
    if (scopeKind === "bin") return `Whole ${terms.group_singular} (${binName})`;
    if (scopeKind === "sub_group") {
      const sg = subGroups.find((g) => g.id === targetGroupId);
      return `${terms.subgroup_singular}: ${sg?.name || `#${targetGroupId}`}`;
    }
    if (scopeKind === "user") {
      const mem = members.find((m) => m.id === targetUserId);
      return `Member: ${mem?.username || `#${targetUserId}`}`;
    }
    const mem = members.find((m) => m.id === targetUserId);
    const prof = profiles.find((p) => p.id === targetProfileId);
    if (mem && prof) return `Profile: ${mem.username} · ${prof.name}`;
    return `Profile: ${prof?.name || editingRule?.target_label || targetProfileId}`;
  }, [
    scopeKind,
    binName,
    subGroups,
    targetGroupId,
    members,
    targetUserId,
    profiles,
    targetProfileId,
    editingRule?.target_label,
    terms.group_singular,
    terms.subgroup_singular,
  ]);

  const deviceSummaryShort = useMemo(() => {
    if (deviceFilterMode === "any") return "All devices (phones, tablets, TVs, web, desktop)";
    const catLabels = deviceCategories
      .map((c) => DEVICE_CATEGORY_OPTIONS.find((opt) => opt.value === c)?.label ?? c)
      .filter(Boolean);
    const patLabels = effectivePatterns.map((p) => `"${p}"`);
    const joined = [...catLabels, ...patLabels].join(", ");
    if (!joined) return "No matching devices selected";
    return deviceFilterMode === "include"
      ? `Only ${joined}`
      : `All devices except ${joined}`;
  }, [deviceFilterMode, deviceCategories, effectivePatterns]);

  const budgetSummaryParts = useMemo(() => {
    const parts: string[] = [];
    if (dailyLimitMinutes > 0) parts.push(`${formatMinutes(dailyLimitMinutes)}/day`);
    if (weekendLimitMinutes > 0) parts.push(`${formatMinutes(weekendLimitMinutes)} Sat–Sun`);
    if (weeklyLimitMinutes > 0) parts.push(`${formatMinutes(weeklyLimitMinutes)}/week`);
    return parts;
  }, [dailyLimitMinutes, weekendLimitMinutes, weeklyLimitMinutes]);

  const plainEnglishSummary = useMemo(() => {
    const actionPhrase =
      enforcementMode === "transcode_only"
        ? "Pause transcoding streams (keeping Direct Play unaffected)"
        : "Stop all playback";
    const schedulePhrase =
      windows.length === 0
        ? "any time of day"
        : `outside allowed hours (${windows.map(formatScheduleWindow).join("; ")})`;
    const budgetPhrase =
      budgetSummaryParts.length > 0
        ? ` or when watch-time reaches ${budgetSummaryParts.join(" / ")}`
        : "";
    const devicePhrase =
      deviceFilterMode === "any" ? "across all devices" : `(${deviceSummaryShort.toLowerCase()})`;
    const gracePhrase =
      graceMinutes > 0
        ? `, with up to +${graceMinutes}m grace to finish the current title.`
        : ", with a hard stop at cutoff.";
    return `${actionPhrase} for ${scopeSummaryLabel} ${devicePhrase} ${schedulePhrase}${budgetPhrase}${gracePhrase}`;
  }, [
    enforcementMode,
    scopeSummaryLabel,
    deviceFilterMode,
    deviceSummaryShort,
    windows,
    budgetSummaryParts,
    graceMinutes,
  ]);

  async function submitRule() {
    if (step1Error) {
      setCurrentStep(0);
      toast.error(step1Error);
      return;
    }

    const finalPatterns = flushDevicePatternDraft();
    if (
      deviceFilterMode !== "any" &&
      deviceCategories.length === 0 &&
      finalPatterns.length === 0
    ) {
      setCurrentStep(1);
      toast.error(
        "Select at least one device category or add a specific device match for the Device Filter.",
      );
      return;
    }

    if (step3Error) {
      setCurrentStep(2);
      toast.error(step3Error);
      return;
    }

    const trimmedName = name.trim();
    let resolvedLabel = binName;
    let payloadGroupId: number | undefined;
    let payloadUserId: number | undefined;
    let payloadProfileId: string | undefined;

    if (scopeKind === "sub_group") {
      const sg = subGroups.find((g) => g.id === targetGroupId);
      payloadGroupId = Number(targetGroupId);
      resolvedLabel = sg?.name || `${terms.subgroup_singular} #${targetGroupId}`;
    } else if (scopeKind === "user") {
      const mem = members.find((m) => m.id === targetUserId);
      payloadUserId = Number(targetUserId);
      resolvedLabel = mem?.username || `Member #${targetUserId}`;
    } else if (scopeKind === "profile") {
      const mem = members.find((m) => m.id === targetUserId);
      const prof = profiles.find((p) => p.id === targetProfileId);
      payloadUserId = Number(targetUserId);
      payloadProfileId = targetProfileId;
      resolvedLabel =
        mem && prof ? `${mem.username} · ${prof.name}` : prof?.name || targetProfileId;
    }

    const payload: TimeRuleInput = {
      name: trimmedName,
      enabled,
      timezone: timezone.trim() || browserTz || "UTC",
      scope_kind: scopeKind,
      enforcement_mode: enforcementMode,
      device_filter_mode: deviceFilterMode,
      device_categories: deviceFilterMode === "any" ? [] : [...deviceCategories],
      device_patterns: finalPatterns,
      ...(payloadGroupId !== undefined ? { target_group_id: payloadGroupId } : {}),
      ...(payloadUserId !== undefined ? { target_user_id: payloadUserId } : {}),
      ...(payloadProfileId !== undefined ? { target_profile_id: payloadProfileId } : {}),
      target_label: resolvedLabel,
      allowed_windows: windows.map((w) => ({
        days: [...w.days].sort((a, b) => a - b),
        start_time: w.start_time,
        end_time: w.end_time,
      })),
      daily_limit_minutes: Math.max(0, Math.floor(dailyLimitMinutes)),
      weekend_limit_minutes: Math.max(0, Math.floor(weekendLimitMinutes)),
      weekly_limit_minutes: Math.max(0, Math.floor(weeklyLimitMinutes)),
      warn_milestones_minutes: [...warnMilestones].sort((a, b) => b - a),
      finish_episode_grace_minutes: graceMinutes,
    };

    setSaving(true);
    try {
      if (editingRule) {
        await api.updateTimeRule(binId, editingRule.id, payload);
        toast.success(`Updated time rule "${trimmedName}".`);
      } else {
        await api.createTimeRule(binId, payload);
        toast.success(`Created time rule "${trimmedName}".`);
      }
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save time rule."));
    } finally {
      setSaving(false);
    }
  }

  function handleFormSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (currentStep < TIME_RULE_STEPS.length - 1) {
      handleNext();
      return;
    }
    void submitRule();
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <DialogHeader className="border-border bg-card/95 shrink-0 gap-3 border-b px-6 pt-5 pb-4 text-start">
          <div className="flex flex-col gap-1">
            <DialogTitle className="flex items-center gap-2">
              <Clock className="text-primary h-5 w-5 shrink-0" />
              {isEdit && editingRule
                ? `Edit ${terms.schedules} Rule — ${editingRule.name}`
                : `New ${terms.schedules} Rule`}
            </DialogTitle>
            <DialogDescription>
              Set {terms.schedules.toLowerCase()}, watch-time budgets, device filters, and calm countdown notices for
              this {terms.group_singular}.
            </DialogDescription>
          </div>
          <WizardStepper
            steps={TIME_RULE_STEPS}
            currentStep={currentStep}
            allowJumpAll={isEdit}
            maxReachedStep={maxReachedStep}
            onSelectStep={handleSelectStep}
          />
        </DialogHeader>

        <form onSubmit={handleFormSubmit} className="flex min-h-0 flex-1 flex-col">
          <div ref={bodyRef} className="min-h-0 flex-1 overflow-y-auto px-6 py-5">
            {/* STEP 1: Who & What */}
            {currentStep === 0 && (
              <div className="flex flex-col gap-5">
                {/* Quick Starter Presets (Create mode) */}
                {!isEdit && (
                  <div className="border-border/80 bg-surface/50 flex flex-col gap-2.5 rounded-xl border p-4">
                    <div className="text-muted-foreground flex items-center gap-1.5 text-[0.7rem] font-semibold tracking-wider uppercase">
                      <Sparkles className="text-primary h-3.5 w-3.5" />
                      Quick Starter Presets
                    </div>
                    <div className="grid gap-2 sm:grid-cols-2">
                      {QUICK_PRESETS.map((preset) => {
                        const isSelected = activePresetId === preset.id;
                        return (
                          <button
                            key={preset.id}
                            type="button"
                            onClick={() => applyPreset(preset)}
                            className={cn(
                              "flex flex-col gap-0.5 rounded-lg border px-3 py-2.5 text-start transition-colors",
                              isSelected
                                ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                                : "border-border bg-background/60 hover:bg-surface-hover text-foreground",
                            )}
                          >
                            <div className="flex items-center justify-between gap-2">
                              <span className="text-xs font-semibold">{preset.name}</span>
                              {isSelected && <Check className="text-primary h-3.5 w-3.5 shrink-0" />}
                            </div>
                            <div className="text-muted-foreground text-[0.7rem] leading-snug">
                              {preset.summary}
                            </div>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                )}

                {/* Name + Enabled */}
                <div className="border-border/80 bg-card/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="tr-name">Rule Name</Label>
                    <Input
                      id="tr-name"
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                      placeholder="e.g. Weeknight Curfew, Mobile & Tablet Curfew"
                    />
                  </div>

                  <div className="border-border bg-surface/50 flex items-start gap-2.5 rounded-lg border px-3.5 py-2.5">
                    <Switch
                      id="tr-enabled"
                      checked={enabled}
                      onCheckedChange={setEnabled}
                      className="mt-0.5 shrink-0"
                    />
                    <div className="flex flex-col gap-0.5">
                      <Label htmlFor="tr-enabled" className="cursor-pointer text-xs font-semibold">
                        Rule Enabled
                      </Label>
                      <p className="text-muted-foreground text-[0.7rem]">
                        Disabled rules stay saved but will not send warnings or pause playback.
                      </p>
                    </div>
                  </div>
                </div>

                {/* Scope Selector */}
                <div className="border-border/80 bg-surface/40 flex flex-col gap-3.5 rounded-xl border p-4">
                  <div className="flex flex-col gap-1.5">
                    <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      Who It Covers (Scope)
                    </Label>
                    <div className="grid grid-cols-2 gap-2 pt-0.5 sm:grid-cols-4">
                      {(
                        [
                          { value: "bin", label: `Whole ${terms.group_singular}`, icon: Boxes },
                          { value: "sub_group", label: terms.subgroup_singular, icon: Layers },
                          { value: "user", label: "Specific Member", icon: User },
                          { value: "profile", label: "Specific Profile", icon: Users },
                        ] as const
                      ).map(({ value, label, icon: Icon }) => {
                        const active = scopeKind === value;
                        return (
                          <button
                            key={value}
                            type="button"
                            aria-pressed={active}
                            onClick={() => {
                              setScopeKind(value);
                              if (value === "sub_group" && !targetGroupId && subGroups[0]) {
                                setTargetGroupId(subGroups[0].id);
                              }
                              if (
                                (value === "user" || value === "profile") &&
                                !targetUserId &&
                                members[0]
                              ) {
                                setTargetUserId(members[0].id);
                              }
                            }}
                            className={cn(
                              "flex items-center justify-center gap-1.5 rounded-lg border px-2.5 py-2 text-xs font-medium transition-colors",
                              active
                                ? "border-primary bg-primary text-primary-foreground shadow-2xs"
                                : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            <Icon className="h-3.5 w-3.5 shrink-0" />
                            <span className="truncate">{label}</span>
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  {scopeKind === "bin" && (
                    <p className="text-muted-foreground text-xs">
                      Applies to all non-admin playback across{" "}
                      <strong className="text-foreground">{binName}</strong>.
                    </p>
                  )}

                  {scopeKind === "sub_group" && (
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="tr-subgroup" className="text-xs">
                        Target {terms.subgroup_singular}
                      </Label>
                      {subGroups.length === 0 ? (
                        <p className="text-warning-label text-xs">
                          No {terms.subgroup_plural} exist in this {terms.group_singular} yet.
                          Create one in Members &amp; {terms.subgroup_plural} first.
                        </p>
                      ) : (
                        <Select value={targetGroupId} onValueChange={setTargetGroupId}>
                          <SelectTrigger id="tr-subgroup" className="w-full">
                            <SelectValue placeholder={`Choose a ${terms.subgroup_singular}`} />
                          </SelectTrigger>
                          <SelectContent>
                            {subGroups.map((sg) => (
                              <SelectItem key={sg.id} value={sg.id}>
                                {sg.name}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      )}
                    </div>
                  )}

                  {(scopeKind === "user" || scopeKind === "profile") && (
                    <div className={cn("grid gap-3", scopeKind === "profile" ? "sm:grid-cols-2" : "")}>
                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="tr-member" className="text-xs">
                          {scopeKind === "profile" ? "Member Account" : "Target Member"}
                        </Label>
                        {members.length === 0 ? (
                          <p className="text-warning-label text-xs">
                            No members are in this Bin yet.
                          </p>
                        ) : (
                          <Select
                            value={targetUserId}
                            onValueChange={(nextUid) => {
                              setTargetUserId(nextUid);
                              if (scopeKind === "profile") {
                                setTargetProfileId("");
                              }
                            }}
                          >
                            <SelectTrigger id="tr-member" className="w-full">
                              <SelectValue placeholder="Choose a member" />
                            </SelectTrigger>
                            <SelectContent>
                              {members.map((m) => (
                                <SelectItem key={m.id} value={m.id}>
                                  {m.username}
                                  {m.sub_group_name ? ` (${m.sub_group_name})` : ""}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        )}
                      </div>

                      {scopeKind === "profile" && (
                        <div className="flex flex-col gap-1.5">
                          <Label htmlFor="tr-profile" className="text-xs">
                            Member Profile
                          </Label>
                          {loadingProfiles ? (
                            <div className="border-border bg-background/60 text-muted-foreground flex h-9 items-center gap-2 rounded-md border px-3 text-xs">
                              <Loader2 className="h-3.5 w-3.5 animate-spin" />
                              Loading profiles...
                            </div>
                          ) : profiles.length === 0 ? (
                            <div className="border-border bg-background/60 text-muted-foreground flex h-9 items-center rounded-md border px-3 text-xs">
                              No profiles found for this account
                            </div>
                          ) : (
                            <Select value={targetProfileId} onValueChange={setTargetProfileId}>
                              <SelectTrigger id="tr-profile" className="w-full">
                                <SelectValue placeholder="Choose a profile" />
                              </SelectTrigger>
                              <SelectContent>
                                {profiles.map((prof) => (
                                  <SelectItem key={prof.id} value={prof.id}>
                                    {prof.name}
                                    {prof.is_child
                                      ? " (Restricted)"
                                      : prof.is_primary
                                        ? " (Primary)"
                                        : ""}
                                  </SelectItem>
                                ))}
                              </SelectContent>
                            </Select>
                          )}
                        </div>
                      )}
                    </div>
                  )}
                </div>

                {/* Enforcement Mode 2-Card Selector */}
                <div className="border-border/80 bg-surface/40 flex flex-col gap-2.5 rounded-xl border p-4">
                  <div className="flex flex-col gap-0.5">
                    <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      Enforcement Mode
                    </Label>
                    <p className="text-muted-foreground text-xs">
                      Choose whether this rule stops all streams or only pauses transcoding.
                    </p>
                  </div>
                  <div className="grid gap-2.5 sm:grid-cols-2">
                    <button
                      type="button"
                      aria-pressed={enforcementMode === "stop_all"}
                      onClick={() => {
                        setActivePresetId(null);
                        setEnforcementMode("stop_all");
                      }}
                      className={cn(
                        "flex items-start gap-2.5 rounded-xl border p-3.5 text-start transition-colors",
                        enforcementMode === "stop_all"
                          ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                          : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                      )}
                    >
                      <OctagonX
                        className={cn(
                          "mt-0.5 h-4 w-4 shrink-0",
                          enforcementMode === "stop_all"
                            ? "text-primary"
                            : "text-muted-foreground",
                        )}
                      />
                      <div className="flex flex-col gap-0.5">
                        <div className="text-xs font-semibold text-foreground">
                          Stop All Playback
                        </div>
                        <p className="text-muted-foreground text-[0.7rem] leading-snug">
                          Stops Direct Play, Remux, and Transcode streams outside viewing hours or
                          when a watch-time budget runs out.
                        </p>
                      </div>
                    </button>

                    <button
                      type="button"
                      aria-pressed={enforcementMode === "transcode_only"}
                      onClick={() => {
                        setActivePresetId(null);
                        setEnforcementMode("transcode_only");
                      }}
                      className={cn(
                        "flex items-start gap-2.5 rounded-xl border p-3.5 text-start transition-colors",
                        enforcementMode === "transcode_only"
                          ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                          : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                      )}
                    >
                      <Zap className="text-info-label mt-0.5 h-4 w-4 shrink-0" />
                      <div className="flex flex-col gap-0.5">
                        <div className="text-xs font-semibold text-foreground">
                          Stop Transcodes Only
                        </div>
                        <p className="text-muted-foreground text-[0.7rem] leading-snug">
                          Only pauses transcoding streams during restricted hours or over budget.
                          Direct Play and Remux streams remain unaffected.
                        </p>
                      </div>
                    </button>
                  </div>
                </div>
              </div>
            )}

            {/* STEP 2: Devices */}
            {currentStep === 1 && (
              <div className="flex flex-col gap-5">
                <div className="border-border/80 bg-surface/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="flex flex-col gap-0.5">
                    <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                      <Smartphone className="h-3.5 w-3.5" />
                      Device Filter
                    </div>
                    <p className="text-muted-foreground text-xs">
                      Target specific device types or nicknamed screens — e.g. limit phones &amp;
                      tablets after 8 PM while keeping TVs allowed.
                    </p>
                  </div>

                  {/* Quick Preset Chips */}
                  <div className="flex flex-wrap gap-1.5">
                    {DEVICE_FILTER_PRESETS.map((preset) => {
                      const isActive =
                        deviceFilterMode === preset.mode &&
                        devicePatterns.length === 0 &&
                        deviceCategories.length === preset.categories.length &&
                        preset.categories.every((c) => deviceCategories.includes(c));
                      return (
                        <button
                          key={preset.id}
                          type="button"
                          aria-pressed={isActive}
                          onClick={() => applyDevicePreset(preset)}
                          className={cn(
                            "rounded-full border px-3 py-1 text-xs font-medium transition-colors",
                            isActive
                              ? "border-primary bg-primary text-primary-foreground shadow-2xs"
                              : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                          )}
                        >
                          {preset.label}
                        </button>
                      );
                    })}
                  </div>

                  {/* Filter Mode Select */}
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="tr-device-filter-mode" className="text-xs">
                      Filter Mode
                    </Label>
                    <Select
                      value={deviceFilterMode}
                      onValueChange={(val) => {
                        setActivePresetId(null);
                        setDeviceFilterMode(val as DeviceFilterMode);
                      }}
                    >
                      <SelectTrigger id="tr-device-filter-mode" className="w-full">
                        <SelectValue placeholder="Choose filter mode" />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="any">All devices (no filter)</SelectItem>
                        <SelectItem value="include">Only apply to matching devices</SelectItem>
                        <SelectItem value="exclude">
                          Apply to all EXCEPT matching devices
                        </SelectItem>
                      </SelectContent>
                    </Select>
                  </div>

                  {deviceFilterMode === "any" ? (
                    <div className="border-info/25 bg-info/10 text-info-label flex items-start gap-2 rounded-lg border px-3.5 py-2.5 text-xs">
                      <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                      <span>
                        Applies to <strong>all devices</strong> — every phone, tablet, TV, console,
                        web browser, and desktop player is covered by this rule.
                      </span>
                    </div>
                  ) : (
                    <div className="flex flex-col gap-4 pt-1">
                      {/* Category Checkboxes (LEFT-aligned directly next to labels) */}
                      <div className="flex flex-col gap-2">
                        <Label className="text-xs">Device Categories</Label>
                        <div className="grid gap-2 sm:grid-cols-2">
                          {DEVICE_CATEGORY_OPTIONS.map((opt) => {
                            const Icon = opt.icon;
                            const checked = deviceCategories.includes(opt.value);
                            const checkboxId = `tr-dev-cat-${opt.value}`;
                            return (
                              <div
                                key={opt.value}
                                className={cn(
                                  "flex items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors",
                                  checked
                                    ? "border-primary/50 bg-primary/10"
                                    : "border-border bg-background/60 hover:bg-accent/50",
                                )}
                              >
                                <Checkbox
                                  id={checkboxId}
                                  checked={checked}
                                  onCheckedChange={(state) =>
                                    toggleDeviceCategory(opt.value, state === true)
                                  }
                                  className="mt-0.5 shrink-0"
                                />
                                <Label
                                  htmlFor={checkboxId}
                                  className="flex min-w-0 cursor-pointer flex-col items-start gap-0.5 font-normal"
                                >
                                  <span className="text-foreground flex items-center gap-1.5 text-xs font-semibold">
                                    <Icon className="text-muted-foreground h-3.5 w-3.5 shrink-0" />
                                    {opt.label}
                                  </span>
                                  <span className="text-muted-foreground text-[0.7rem] leading-snug">
                                    {opt.hint}
                                  </span>
                                </Label>
                              </div>
                            );
                          })}
                        </div>
                      </div>

                      {/* Known Device Picker + Custom Pattern Pill Input */}
                      <div className="flex flex-col gap-3">
                        <div className="flex flex-col gap-0.5">
                          <Label htmlFor="tr-device-pattern-input" className="text-xs">
                            Specific Devices / Name Matches
                          </Label>
                          <p className="text-muted-foreground text-[0.7rem]">
                            Match by friendly device nickname or client name (e.g. &quot;Alex&apos;s
                            iPad&quot;, &quot;Office Apple TV&quot;).
                          </p>
                        </div>

                        {(loadingDevices || knownDeviceOptions.length > 0) && (
                          <div className="flex flex-col gap-1.5">
                            <Label
                              htmlFor="tr-known-device-pick"
                              className="text-muted-foreground text-[0.7rem]"
                            >
                              Quick-Pick Known Bin Device
                            </Label>
                            {loadingDevices ? (
                              <div className="border-border bg-background/60 text-muted-foreground flex h-9 items-center gap-2 rounded-md border px-3 text-xs">
                                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                                Loading Bin devices...
                              </div>
                            ) : (
                              <Select
                                value={quickPickValue}
                                onValueChange={(val) => {
                                  if (val) {
                                    addDevicePattern(val);
                                    setQuickPickValue("");
                                  }
                                }}
                              >
                                <SelectTrigger id="tr-known-device-pick" className="w-full">
                                  <SelectValue placeholder="Pick a known Bin device to add..." />
                                </SelectTrigger>
                                <SelectContent>
                                  {knownDeviceOptions.map((opt) => {
                                    const alreadyAdded = devicePatterns.some(
                                      (p) => p.toLowerCase() === opt.pattern.toLowerCase(),
                                    );
                                    return (
                                      <SelectItem
                                        key={opt.pattern}
                                        value={opt.pattern}
                                        disabled={alreadyAdded}
                                      >
                                        <span>{opt.primaryLabel}</span>
                                        {opt.metaLabel && (
                                          <span className="text-muted-foreground ml-1.5 text-xs">
                                            ({opt.metaLabel})
                                          </span>
                                        )}
                                        {alreadyAdded && (
                                          <span className="text-muted-foreground ml-1.5 text-xs">
                                            · Added
                                          </span>
                                        )}
                                      </SelectItem>
                                    );
                                  })}
                                </SelectContent>
                              </Select>
                            )}
                          </div>
                        )}

                        <div className="flex items-center gap-2">
                          <Input
                            id="tr-device-pattern-input"
                            value={devicePatternDraft}
                            onChange={(e) => setDevicePatternDraft(e.target.value)}
                            onKeyDown={(e) => {
                              if (e.key === "Enter") {
                                e.preventDefault();
                                addDevicePattern(devicePatternDraft);
                              }
                            }}
                            placeholder="e.g. Alex's iPad or Office Apple TV"
                          />
                          <Button
                            type="button"
                            variant="secondary"
                            size="sm"
                            disabled={!devicePatternDraft.trim()}
                            onClick={() => addDevicePattern(devicePatternDraft)}
                          >
                            <Plus className="h-3.5 w-3.5" />
                            Add
                          </Button>
                        </div>

                        {devicePatterns.length > 0 && (
                          <div className="flex flex-wrap gap-1.5">
                            {devicePatterns.map((pattern) => (
                              <Badge
                                key={pattern}
                                variant="secondary"
                                className="gap-1 py-1 pr-1 pl-2.5 text-xs font-medium"
                              >
                                <span>{pattern}</span>
                                <button
                                  type="button"
                                  onClick={() => removeDevicePattern(pattern)}
                                  aria-label={`Remove device match ${pattern}`}
                                  className="hover:bg-foreground/15 inline-flex h-4 w-4 items-center justify-center rounded-sm transition-colors"
                                >
                                  <X className="h-3 w-3" />
                                </button>
                              </Badge>
                            ))}
                          </div>
                        )}
                      </div>

                      {/* Live Plain-English Device Summary Banner */}
                      {deviceFilterPreview ? (
                        <div className="border-info/25 bg-info/10 text-info-label flex items-start gap-2 rounded-lg border px-3 py-2.5 text-xs">
                          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                          <span>{deviceFilterPreview}</span>
                        </div>
                      ) : (
                        <div className="border-warning/30 bg-warning/10 text-warning-label flex items-start gap-2 rounded-lg border px-3 py-2.5 text-xs">
                          <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                          <span>
                            Select at least one device category or add a specific device match to
                            continue with this filter.
                          </span>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              </div>
            )}

            {/* STEP 3: Schedule & Limits */}
            {currentStep === 2 && (
              <div className="flex flex-col gap-5">
                {/* Timezone Selector */}
                <div className="border-border/80 bg-card/40 flex flex-col gap-1.5 rounded-xl border p-4">
                  <Label htmlFor="tr-tz">Schedule Timezone</Label>
                  <Select value={timezone} onValueChange={setTimezone}>
                    <SelectTrigger id="tr-tz" className="w-full">
                      <SelectValue placeholder="Select timezone" />
                    </SelectTrigger>
                    <SelectContent>
                      {timezoneOptions.map((tz) => (
                        <SelectItem key={tz} value={tz}>
                          {tz}
                          {tz === browserTz ? " (Local)" : ""}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <p className="text-muted-foreground text-[0.7rem]">
                    Viewing windows and daily watch-time resets are evaluated in this timezone.
                  </p>
                </div>

                {/* Allowed Viewing Windows */}
                <div className="border-border/80 bg-surface/40 flex flex-col gap-3 rounded-xl border p-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                        <Moon className="h-3.5 w-3.5" />
                        Allowed Viewing Windows
                      </div>
                      <p className="text-muted-foreground mt-0.5 text-xs">
                        Playback is permitted only inside these windows. Leave empty to allow 24/7.
                      </p>
                    </div>
                    <Button type="button" size="sm" variant="secondary" onClick={addWindow}>
                      <Plus className="h-3.5 w-3.5" />
                      Add Window
                    </Button>
                  </div>

                  {windows.length === 0 ? (
                    <div className="border-border/70 bg-background/50 text-muted-foreground flex items-center gap-2 rounded-lg border border-dashed px-3.5 py-3 text-xs">
                      <Clock className="h-4 w-4 shrink-0" />
                      <span>
                        <strong className="text-foreground">24/7 Viewing Allowed</strong> — no
                        schedule curfew configured. Add a window to enforce{" "}
                        {terms.schedule_closed.toLowerCase()} or peak-hour rules.
                      </span>
                    </div>
                  ) : (
                    <div className="flex flex-col gap-3">
                      {windows.map((win, idx) => {
                        const windowInvalid =
                          win.days.length === 0 ||
                          !win.start_time ||
                          !win.end_time ||
                          win.start_time === win.end_time;
                        return (
                          <div
                            key={idx}
                            className={cn(
                              "bg-background/60 flex flex-col gap-3 rounded-lg border p-3.5",
                              windowInvalid ? "border-warning/60" : "border-border",
                            )}
                          >
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <div className="flex flex-wrap items-center gap-1">
                                {DAY_PILLS.map(({ day, label }) => {
                                  const selected = win.days.includes(day);
                                  return (
                                    <button
                                      key={day}
                                      type="button"
                                      onClick={() => toggleWindowDay(idx, day)}
                                      aria-pressed={selected}
                                      className={cn(
                                        "h-7 min-w-[2.4rem] rounded-md border px-2 text-xs font-medium transition-colors",
                                        selected
                                          ? "border-primary bg-primary text-primary-foreground"
                                          : "border-border bg-secondary/40 text-muted-foreground hover:bg-secondary hover:text-foreground",
                                      )}
                                    >
                                      {label}
                                    </button>
                                  );
                                })}
                              </div>

                              <div className="flex items-center gap-1">
                                <Button
                                  type="button"
                                  size="xs"
                                  variant="ghost"
                                  onClick={() => setWindowDays(idx, [0, 1, 2, 3, 4])}
                                >
                                  Sun–Thu
                                </Button>
                                <Button
                                  type="button"
                                  size="xs"
                                  variant="ghost"
                                  onClick={() => setWindowDays(idx, [5, 6])}
                                >
                                  Fri–Sat
                                </Button>
                                <Button
                                  type="button"
                                  size="xs"
                                  variant="ghost"
                                  onClick={() => setWindowDays(idx, [0, 1, 2, 3, 4, 5, 6])}
                                >
                                  Daily
                                </Button>
                                <Button
                                  type="button"
                                  size="icon-xs"
                                  variant="ghost"
                                  aria-label={`Remove window ${idx + 1}`}
                                  className="text-destructive hover:text-destructive"
                                  onClick={() => removeWindow(idx)}
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </Button>
                              </div>
                            </div>

                            <div className="grid grid-cols-2 gap-3">
                              <div className="flex flex-col gap-1">
                                <Label
                                  htmlFor={`win-start-${idx}`}
                                  className="text-muted-foreground text-[0.7rem]"
                                >
                                  Start Time
                                </Label>
                                <Input
                                  id={`win-start-${idx}`}
                                  type="time"
                                  value={win.start_time}
                                  onChange={(e) =>
                                    updateWindowTime(idx, "start_time", e.target.value)
                                  }
                                />
                              </div>
                              <div className="flex flex-col gap-1">
                                <Label
                                  htmlFor={`win-end-${idx}`}
                                  className="text-muted-foreground text-[0.7rem]"
                                >
                                  End Time
                                </Label>
                                <Input
                                  id={`win-end-${idx}`}
                                  type="time"
                                  value={win.end_time}
                                  onChange={(e) =>
                                    updateWindowTime(idx, "end_time", e.target.value)
                                  }
                                />
                              </div>
                            </div>

                            {windowInvalid && (
                              <p className="text-warning-label text-[0.72rem]">
                                {win.days.length === 0
                                  ? "Select at least one day for this window."
                                  : "Start and end times must both be set and cannot match."}
                              </p>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>

                {/* Watch-Time Budgets (Daily, Weekend, Weekly — hours & minutes inputs) */}
                <div className="border-border/80 bg-surface/40 flex flex-col gap-3 rounded-xl border p-4">
                  <div className="flex flex-col gap-0.5">
                    <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                      <Timer className="h-3.5 w-3.5" />
                      Watch-Time Budgets
                    </div>
                    <p className="text-muted-foreground text-xs">
                      Leave at 0 for unlimited viewing. Set hours and minutes for daily, weekend,
                      or weekly caps.
                    </p>
                  </div>

                  <div className="grid gap-3 sm:grid-cols-3">
                    <DurationBudgetInput
                      idPrefix="tr-daily"
                      label="Daily Limit"
                      totalMinutes={dailyLimitMinutes}
                      maxMinutes={1440}
                      emptyLabel="Unlimited"
                      activeFormatter={(m) => `${formatMinutes(m)}/day`}
                      quickOptions={[
                        { label: "Off", minutes: 0 },
                        { label: "1h", minutes: 60 },
                        { label: "2h", minutes: 120 },
                        { label: "3h", minutes: 180 },
                      ]}
                      onChange={(m) => {
                        setActivePresetId(null);
                        setDailyLimitMinutes(m);
                      }}
                    />

                    <DurationBudgetInput
                      idPrefix="tr-weekend"
                      label="Weekend Limit"
                      totalMinutes={weekendLimitMinutes}
                      maxMinutes={1440}
                      emptyLabel="Same as daily"
                      activeFormatter={(m) => `${formatMinutes(m)} Sat–Sun`}
                      quickOptions={[
                        { label: "Same", minutes: 0 },
                        { label: "2h", minutes: 120 },
                        { label: "3h", minutes: 180 },
                        { label: "4h", minutes: 240 },
                      ]}
                      onChange={(m) => {
                        setActivePresetId(null);
                        setWeekendLimitMinutes(m);
                      }}
                    />

                    <DurationBudgetInput
                      idPrefix="tr-weekly"
                      label="Weekly Limit"
                      totalMinutes={weeklyLimitMinutes}
                      maxMinutes={10080}
                      emptyLabel="Unlimited"
                      activeFormatter={(m) => `${formatMinutes(m)}/week`}
                      quickOptions={[
                        { label: "Off", minutes: 0 },
                        { label: "7h", minutes: 420 },
                        { label: "10h", minutes: 600 },
                        { label: "14h", minutes: 840 },
                      ]}
                      onChange={(m) => {
                        setActivePresetId(null);
                        setWeeklyLimitMinutes(m);
                      }}
                    />
                  </div>
                </div>
              </div>
            )}

            {/* STEP 4: Warnings & Review */}
            {currentStep === 3 && (
              <div className="flex flex-col gap-5">
                {/* Smart On-Screen Messages & Grace Period */}
                <div className="border-border/80 bg-surface/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="flex items-center justify-between gap-2">
                    <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                      <Bell className="h-3.5 w-3.5" />
                      On-Screen Warnings &amp; Grace
                    </div>
                    <Badge variant="outline" className="text-[0.65rem]">
                      Non-spammy milestones
                    </Badge>
                  </div>

                  <div className="border-info/25 bg-info/10 text-info-label flex items-start gap-2 rounded-lg border px-3 py-2 text-xs">
                    <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span>
                      Viewers receive a single calm on-screen notice as each selected milestone is
                      crossed — never repeated every minute.
                    </span>
                  </div>

                  <div className="flex flex-col gap-2">
                    <Label className="text-xs">Warning Milestones Before Cutoff</Label>
                    <div className="flex flex-wrap gap-2">
                      {WARN_MILESTONE_OPTIONS.map((mins) => {
                        const active = warnMilestones.includes(mins);
                        return (
                          <button
                            key={mins}
                            type="button"
                            aria-pressed={active}
                            onClick={() => toggleMilestone(mins)}
                            className={cn(
                              "rounded-lg border px-3 py-1.5 text-xs font-medium tabular-nums transition-colors",
                              active
                                ? "border-primary bg-primary text-primary-foreground shadow-2xs"
                                : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            {mins}m left
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  <div className="border-border/60 flex flex-col gap-2 border-t pt-3.5">
                    <div>
                      <Label className="text-xs">
                        Finish-Current-Title Grace Period
                      </Label>
                      <p className="text-muted-foreground mt-0.5 text-[0.7rem]">
                        Applies to any movie, episode, or audiobook. If what&apos;s playing has
                        fewer than this many minutes remaining at cutoff, playback finishes
                        smoothly instead of cutting off the ending.
                      </p>
                    </div>
                    <div className="flex flex-wrap gap-2">
                      {GRACE_OPTIONS.map((mins) => {
                        const active = graceMinutes === mins;
                        return (
                          <button
                            key={mins}
                            type="button"
                            aria-pressed={active}
                            onClick={() => {
                              setActivePresetId(null);
                              setGraceMinutes(mins);
                            }}
                            className={cn(
                              "rounded-lg border px-3 py-1.5 text-xs font-medium tabular-nums transition-colors",
                              active
                                ? "border-primary bg-primary text-primary-foreground shadow-2xs"
                                : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            {mins === 0 ? "Off (Hard Stop)" : `+${mins}m grace`}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>

                {/* Live Plain-English Rule Summary Card */}
                <div className="border-primary/30 bg-card flex flex-col gap-3.5 rounded-xl border p-4 shadow-2xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <ShieldCheck className="text-primary h-4 w-4 shrink-0" />
                      <span className="text-sm font-semibold text-foreground">
                        {name.trim() || "Untitled Time Rule"}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge variant={enabled ? "success" : "outline"}>
                        {enabled ? "Active on Save" : "Saved Disabled"}
                      </Badge>
                      <Badge
                        variant={enforcementMode === "transcode_only" ? "info" : "secondary"}
                      >
                        {enforcementMode === "transcode_only"
                          ? "Stop Transcodes Only"
                          : "Stop All Playback"}
                      </Badge>
                    </div>
                  </div>

                  <p className="border-border/60 bg-surface/60 text-foreground rounded-lg border px-3.5 py-2.5 text-xs leading-relaxed">
                    {plainEnglishSummary}
                  </p>

                  <dl className="grid gap-2.5 text-xs sm:grid-cols-2">
                    <div className="border-border/60 bg-surface/35 flex flex-col gap-0.5 rounded-lg border px-3 py-2">
                      <dt className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        Scope
                      </dt>
                      <dd className="text-foreground font-medium">{scopeSummaryLabel}</dd>
                    </div>

                    <div className="border-border/60 bg-surface/35 flex flex-col gap-0.5 rounded-lg border px-3 py-2">
                      <dt className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        Devices
                      </dt>
                      <dd className="text-foreground font-medium">{deviceSummaryShort}</dd>
                    </div>

                    <div className="border-border/60 bg-surface/35 flex flex-col gap-0.5 rounded-lg border px-3 py-2">
                      <dt className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        Schedule ({timezone})
                      </dt>
                      <dd className="text-foreground font-medium">
                        {windows.length === 0
                          ? "24/7 Allowed (no curfew)"
                          : windows.map(formatScheduleWindow).join(" · ")}
                      </dd>
                    </div>

                    <div className="border-border/60 bg-surface/35 flex flex-col gap-0.5 rounded-lg border px-3 py-2">
                      <dt className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        Quotas &amp; Notices
                      </dt>
                      <dd className="text-foreground font-medium">
                        {budgetSummaryParts.length > 0
                          ? budgetSummaryParts.join(" · ")
                          : "No watch-time caps"}
                        {" · "}
                        {warnMilestones.length > 0
                          ? `Warn ${[...warnMilestones].sort((a, b) => b - a).map((m) => `${m}m`).join(", ")}`
                          : "No warnings"}
                        {" · "}
                        {graceMinutes > 0 ? `+${graceMinutes}m grace` : "Hard stop"}
                      </dd>
                    </div>
                  </dl>
                </div>
              </div>
            )}
          </div>

          <WizardFooter
            currentStep={currentStep}
            totalSteps={TIME_RULE_STEPS.length}
            busy={saving}
            canAdvance={canAdvanceCurrentStep}
            submitLabel={isEdit ? "Save Changes" : "Create Time Rule"}
            savingLabel="Saving..."
            onCancel={() => onOpenChange(false)}
            onBack={handleBack}
            onNext={handleNext}
            extraAction={
              isEdit && currentStep < TIME_RULE_STEPS.length - 1 ? (
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={saving || Boolean(step1Error || step2Error || step3Error)}
                  onClick={() => void submitRule()}
                >
                  {saving ? (
                    <>
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      Saving...
                    </>
                  ) : (
                    "Save Changes"
                  )}
                </Button>
              ) : undefined
            }
          />
        </form>
      </DialogContent>
    </Dialog>
  );
}
