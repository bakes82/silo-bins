import {
  AlertTriangle,
  Bell,
  Boxes,
  CalendarDays,
  CheckCircle2,
  Clock,
  Eye,
  Globe,
  Hourglass,
  Layers,
  Monitor,
  Moon,
  Pencil,
  Play,
  Plus,
  ScrollText,
  SlidersHorizontal,
  Smartphone,
  Snowflake,
  Sun,
  Timer,
  Tv,
  User,
  Users,
  Zap,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";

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
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { Switch } from "@/components/ui/switch";
import {
  formatFrozenUntil,
  formatMinutes,
  formatScheduleWindow,
  pct,
} from "@/lib/format";
import { GENERIC_TERMS, useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  AccessGroup,
  BinMemberView,
  ScheduleWindow,
  TerminologyTerms,
  TimeRuleStatus,
} from "@/types";

export interface TimeControlsCalendarViewProps {
  rules: TimeRuleStatus[];
  subGroups: AccessGroup[];
  members: BinMemberView[];
  readOnly: boolean;
  canEditRules?: boolean;
  busyRuleId: string | null;
  onEditRule: (rule: TimeRuleStatus) => void;
  onOpenWatchLog: (rule: TimeRuleStatus) => void;
  onOpenAdjust: (rule: TimeRuleStatus) => void;
  onOpenFreeze: (rule: TimeRuleStatus) => void;
  onUnfreeze: (rule: TimeRuleStatus) => Promise<void> | void;
  onToggleEnabled: (rule: TimeRuleStatus, enabled: boolean) => Promise<void> | void;
  onCreateFromSlot: (window: ScheduleWindow) => void;
}

type CalendarDisplayMode = "allowed" | "blocked";

interface RuleColorPalette {
  id: string;
  dot: string;
  blockBg: string;
  blockBorder: string;
  blockRail: string;
  blockText: string;
  chipActive: string;
  blockedBg: string;
  blockedRail: string;
}

const RULE_PALETTES: RuleColorPalette[] = [
  {
    id: "blue",
    dot: "bg-sky-400",
    blockBg: "bg-sky-500/15 hover:bg-sky-500/22",
    blockBorder: "border-sky-400/35",
    blockRail: "border-l-sky-400",
    blockText: "text-sky-100",
    chipActive: "border-sky-400/50 bg-sky-500/15 text-sky-200",
    blockedBg: "bg-sky-500/10 hover:bg-sky-500/18",
    blockedRail: "border-l-sky-400/80",
  },
  {
    id: "emerald",
    dot: "bg-emerald-400",
    blockBg: "bg-emerald-500/15 hover:bg-emerald-500/22",
    blockBorder: "border-emerald-400/35",
    blockRail: "border-l-emerald-400",
    blockText: "text-emerald-100",
    chipActive: "border-emerald-400/50 bg-emerald-500/15 text-emerald-200",
    blockedBg: "bg-emerald-500/10 hover:bg-emerald-500/18",
    blockedRail: "border-l-emerald-400/80",
  },
  {
    id: "violet",
    dot: "bg-violet-400",
    blockBg: "bg-violet-500/15 hover:bg-violet-500/22",
    blockBorder: "border-violet-400/35",
    blockRail: "border-l-violet-400",
    blockText: "text-violet-100",
    chipActive: "border-violet-400/50 bg-violet-500/15 text-violet-200",
    blockedBg: "bg-violet-500/10 hover:bg-violet-500/18",
    blockedRail: "border-l-violet-400/80",
  },
  {
    id: "amber",
    dot: "bg-amber-400",
    blockBg: "bg-amber-500/15 hover:bg-amber-500/22",
    blockBorder: "border-amber-400/35",
    blockRail: "border-l-amber-400",
    blockText: "text-amber-100",
    chipActive: "border-amber-400/50 bg-amber-500/15 text-amber-200",
    blockedBg: "bg-amber-500/10 hover:bg-amber-500/18",
    blockedRail: "border-l-amber-400/80",
  },
  {
    id: "rose",
    dot: "bg-rose-400",
    blockBg: "bg-rose-500/15 hover:bg-rose-500/22",
    blockBorder: "border-rose-400/35",
    blockRail: "border-l-rose-400",
    blockText: "text-rose-100",
    chipActive: "border-rose-400/50 bg-rose-500/15 text-rose-200",
    blockedBg: "bg-rose-500/10 hover:bg-rose-500/18",
    blockedRail: "border-l-rose-400/80",
  },
  {
    id: "cyan",
    dot: "bg-cyan-400",
    blockBg: "bg-cyan-500/15 hover:bg-cyan-500/22",
    blockBorder: "border-cyan-400/35",
    blockRail: "border-l-cyan-400",
    blockText: "text-cyan-100",
    chipActive: "border-cyan-400/50 bg-cyan-500/15 text-cyan-200",
    blockedBg: "bg-cyan-500/10 hover:bg-cyan-500/18",
    blockedRail: "border-l-cyan-400/80",
  },
];

const DAY_HEADERS = [
  { day: 0, short: "Sun", full: "Sunday" },
  { day: 1, short: "Mon", full: "Monday" },
  { day: 2, short: "Tue", full: "Tuesday" },
  { day: 3, short: "Wed", full: "Wednesday" },
  { day: 4, short: "Thu", full: "Thursday" },
  { day: 5, short: "Fri", full: "Friday" },
  { day: 6, short: "Sat", full: "Saturday" },
] as const;

const HOURS = Array.from({ length: 24 }, (_, i) => i);
const HOUR_HEIGHT = 44; // px per hour -> 1056px total height
const TOTAL_GRID_HEIGHT = 24 * HOUR_HEIGHT;

interface RawEventSegment {
  id: string;
  rule: TimeRuleStatus;
  palette: RuleColorPalette;
  day: number; // 0=Sun..6=Sat
  startMin: number; // 0..1440
  endMin: number; // 0..1440
  kind: CalendarDisplayMode;
  scopeLabel: string;
}

interface PositionedEvent extends RawEventSegment {
  lane: number;
  totalLanes: number;
}

function parseTimeToMinutes(hhmm: string, isEnd = false): number {
  const m = hhmm.trim().match(/^(\d{1,2}):(\d{2})$/);
  if (!m) return 0;
  const h = Math.min(24, Math.max(0, Number(m[1])));
  const min = Math.min(59, Math.max(0, Number(m[2])));
  if (h === 24) return 1440;
  // Treat 23:59 as end-of-day (24:00) only for end_time so full-day/curfew inversion has no 1m sliver
  if (isEnd && h === 23 && min === 59) return 1440;
  return h * 60 + min;
}

function formatHourAxis(hour: number): string {
  if (hour === 0) return "12 AM";
  if (hour < 12) return `${hour} AM`;
  if (hour === 12) return "12 PM";
  return `${hour - 12} PM`;
}

function formatMinTo12h(totalMin: number, isEnd = false): string {
  const clamped = Math.max(0, Math.min(1440, Math.round(totalMin)));
  if (clamped === 0) return "12:00 AM";
  if (clamped === 1440) return isEnd ? "11:59 PM" : "12:00 AM";
  const h24 = Math.floor(clamped / 60);
  const m = clamped % 60;
  const suffix = h24 >= 12 ? "PM" : "AM";
  const h12 = h24 % 12 === 0 ? 12 : h24 % 12;
  return `${h12}:${String(m).padStart(2, "0")} ${suffix}`;
}

function formatMinToHHMM(totalMin: number): string {
  const clamped = Math.max(0, Math.min(1439, Math.round(totalMin)));
  const h = Math.floor(clamped / 60);
  const m = clamped % 60;
  return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}`;
}

function stripScopePrefix(label: string, prefix: string): string {
  const lower = label.toLowerCase();
  const pLower = prefix.toLowerCase();
  if (lower.startsWith(pLower)) return label.slice(prefix.length).trim();
  return label;
}

function resolveScopeText(
  rule: TimeRuleStatus,
  subGroups: AccessGroup[],
  members: BinMemberView[],
  terms: TerminologyTerms,
): { icon: typeof Boxes; shortLabel: string; fullLabel: string } {
  switch (rule.scope_kind) {
    case "sub_group": {
      const matched = subGroups.find((g) => Number(g.id) === rule.target_group_id);
      const raw = rule.target_label
        ? stripScopePrefix(
            stripScopePrefix(rule.target_label, `${terms.subgroup_singular}:`),
            `${GENERIC_TERMS.subgroup_singular}:`,
          )
        : matched?.name ||
          (rule.target_group_id ? `#${rule.target_group_id}` : terms.subgroup_singular);
      return { icon: Layers, shortLabel: raw, fullLabel: `${terms.subgroup_singular}: ${raw}` };
    }
    case "user": {
      const matched = members.find((m) => Number(m.id) === rule.target_user_id);
      const raw = rule.target_label
        ? stripScopePrefix(rule.target_label, "Member:")
        : matched?.username || (rule.target_user_id ? `#${rule.target_user_id}` : "Member");
      return { icon: User, shortLabel: raw, fullLabel: `Member: ${raw}` };
    }
    case "profile": {
      const raw = rule.target_label
        ? stripScopePrefix(rule.target_label, "Profile:")
        : rule.target_profile_id || "Profile";
      return { icon: Users, shortLabel: raw, fullLabel: `Profile: ${raw}` };
    }
    case "bin":
    default:
      return {
        icon: Boxes,
        shortLabel: `Entire ${terms.group_singular}`,
        fullLabel: `Entire ${terms.group_singular}`,
      };
  }
}

function ruleStatusBadgeMeta(rule: TimeRuleStatus) {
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
      return { variant: "dangerSoft" as const, icon: Moon, label: "Outside Hours" };
    case "blocked_quota":
      return { variant: "dangerSoft" as const, icon: Hourglass, label: "Limit Reached" };
    case "ok":
    default:
      return { variant: "success" as const, icon: CheckCircle2, label: "Active" };
  }
}

function formatDeviceCategoryShort(cat: string): string {
  switch (cat) {
    case "mobile_tablet":
      return "Phones & Tablets";
    case "tv_living_room":
      return "TVs";
    case "web":
      return "Web";
    case "desktop":
      return "Desktop";
    default:
      return cat;
  }
}

function formatDeviceCategoryFull(cat: string): string {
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

function getDeviceFilterSummary(rule: TimeRuleStatus): {
  shortTag: string;
  fullLabel: string;
  mode: "include" | "exclude";
  icon: typeof Smartphone;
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

  const shortCats = cats.map(formatDeviceCategoryShort);
  const fullCats = cats.map(formatDeviceCategoryFull);

  let shortTag: string;
  if (mode === "include") {
    if (shortCats.length > 0) {
      shortTag = `${shortCats.join(" + ")} only`;
      if (patterns.length > 0) shortTag += ` +${patterns.length}`;
    } else {
      shortTag =
        patterns.length === 1
          ? `Only "${patterns[0]}"`
          : `Only "${patterns[0]}" +${patterns.length - 1}`;
    }
  } else {
    if (shortCats.length > 0) {
      shortTag = `Excludes ${shortCats.join(" & ")}`;
      if (patterns.length > 0) shortTag += ` +${patterns.length}`;
    } else {
      shortTag =
        patterns.length === 1
          ? `Excludes "${patterns[0]}"`
          : `Excludes "${patterns[0]}" +${patterns.length - 1}`;
    }
  }

  const fullParts = [...fullCats, ...patterns.map((p) => `"${p}"`)];
  const fullLabel =
    mode === "include"
      ? `${fullParts.join(", ")} only`
      : `Excludes ${fullParts.join(", ")}`;

  return { shortTag, fullLabel, mode, icon };
}

function mergeIntervals(intervals: Array<[number, number]>): Array<[number, number]> {
  if (intervals.length === 0) return [];
  const sorted = [...intervals]
    .map(([s, e]): [number, number] => [Math.max(0, s), Math.min(1440, e)])
    .filter(([s, e]) => e > s)
    .sort((a, b) => a[0] - b[0] || a[1] - b[1]);
  if (sorted.length === 0) return [];
  const out: Array<[number, number]> = [sorted[0]];
  for (let i = 1; i < sorted.length; i++) {
    const [s, e] = sorted[i];
    const prev = out[out.length - 1];
    if (s <= prev[1]) {
      prev[1] = Math.max(prev[1], e);
    } else {
      out.push([s, e]);
    }
  }
  return out;
}

function invertIntervals(allowed: Array<[number, number]>): Array<[number, number]> {
  const merged = mergeIntervals(allowed);
  if (merged.length === 0) return [[0, 1440]];
  const blocked: Array<[number, number]> = [];
  let cursor = 0;
  for (const [s, e] of merged) {
    if (s > cursor) blocked.push([cursor, s]);
    cursor = Math.max(cursor, e);
  }
  if (cursor < 1440) blocked.push([cursor, 1440]);
  return blocked;
}

/**
 * Expand a rule's ScheduleWindows into per-day [startMin, endMin] segments,
 * properly splitting overnight ranges (e.g. 22:00 -> 06:00) across midnight.
 */
function buildRuleDayIntervals(
  rule: TimeRuleStatus,
  mode: CalendarDisplayMode,
): Record<number, Array<[number, number]>> {
  const allowedByDay: Record<number, Array<[number, number]>> = {
    0: [],
    1: [],
    2: [],
    3: [],
    4: [],
    5: [],
    6: [],
  };

  for (const w of rule.allowed_windows ?? []) {
    const days = w.days?.length ? w.days : [0, 1, 2, 3, 4, 5, 6];
    const start = parseTimeToMinutes(w.start_time || "00:00", false);
    const end = parseTimeToMinutes(w.end_time || "23:59", true);
    if (start === end) continue;

    for (const rawDay of days) {
      const d = ((rawDay % 7) + 7) % 7;
      if (end > start) {
        allowedByDay[d].push([start, end]);
      } else {
        // Overnight window: split at midnight into d [start..1440] and d+1 [0..end]
        if (start < 1440) allowedByDay[d].push([start, 1440]);
        if (end > 0) allowedByDay[(d + 1) % 7].push([0, end]);
      }
    }
  }

  const out: Record<number, Array<[number, number]>> = {
    0: [],
    1: [],
    2: [],
    3: [],
    4: [],
    5: [],
    6: [],
  };
  for (let d = 0; d < 7; d++) {
    out[d] =
      mode === "allowed"
        ? mergeIntervals(allowedByDay[d])
        : invertIntervals(allowedByDay[d]);
  }
  return out;
}

/**
 * Standard Outlook-style lane packing: groups overlapping events in a day column into
 * connected collision clusters so simultaneous windows render cleanly side-by-side.
 */
function layoutDayEvents(segments: RawEventSegment[]): PositionedEvent[] {
  if (segments.length === 0) return [];
  const sorted = [...segments].sort(
    (a, b) =>
      a.startMin - b.startMin ||
      b.endMin - b.startMin - (a.endMin - a.startMin) ||
      a.rule.name.localeCompare(b.rule.name),
  );

  const clusters: RawEventSegment[][] = [];
  let current: RawEventSegment[] = [];
  let clusterEnd = -1;

  for (const seg of sorted) {
    if (current.length === 0 || seg.startMin < clusterEnd) {
      current.push(seg);
      clusterEnd = Math.max(clusterEnd, seg.endMin);
    } else {
      clusters.push(current);
      current = [seg];
      clusterEnd = seg.endMin;
    }
  }
  if (current.length > 0) clusters.push(current);

  const positioned: PositionedEvent[] = [];
  for (const cluster of clusters) {
    const laneEnds: number[] = [];
    const assigned: Array<{ seg: RawEventSegment; lane: number }> = [];

    for (const seg of cluster) {
      let lane = laneEnds.findIndex((end) => end <= seg.startMin);
      if (lane === -1) {
        lane = laneEnds.length;
        laneEnds.push(seg.endMin);
      } else {
        laneEnds[lane] = seg.endMin;
      }
      assigned.push({ seg, lane });
    }

    const totalLanes = Math.max(1, laneEnds.length);
    for (const item of assigned) {
      positioned.push({
        ...item.seg,
        lane: item.lane,
        totalLanes,
      });
    }
  }

  return positioned;
}

function getNowInTimezone(tz: string): { dayOfWeek: number; minutesOfDay: number; weekDates: number[] } {
  const now = new Date();
  let dayOfWeek = now.getDay();
  let minutesOfDay = now.getHours() * 60 + now.getMinutes();
  let localYear = now.getFullYear();
  let localMonth = now.getMonth() + 1;
  let localDay = now.getDate();

  try {
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone: tz || undefined,
      weekday: "short",
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
      hourCycle: "h23",
    }).formatToParts(now);

    const map: Record<string, string> = {};
    for (const p of parts) {
      map[p.type] = p.value;
    }
    const wkMap: Record<string, number> = {
      Sun: 0,
      Mon: 1,
      Tue: 2,
      Wed: 3,
      Thu: 4,
      Fri: 5,
      Sat: 6,
    };
    if (map.weekday && wkMap[map.weekday] !== undefined) {
      dayOfWeek = wkMap[map.weekday];
    }
    const h = Number(map.hour ?? 0) % 24;
    const m = Number(map.minute ?? 0);
    minutesOfDay = h * 60 + m;
    localYear = Number(map.year ?? localYear);
    localMonth = Number(map.month ?? localMonth);
    localDay = Number(map.day ?? localDay);
  } catch {
    // fallback to browser local time
  }

  // Compute Sunday..Saturday calendar day numbers for the current week
  const todayUtcNoon = new Date(Date.UTC(localYear, localMonth - 1, localDay, 12, 0, 0));
  const sundayUtc = new Date(todayUtcNoon.getTime() - dayOfWeek * 86_400_000);
  const weekDates = Array.from({ length: 7 }, (_, i) => {
    const d = new Date(sundayUtc.getTime() + i * 86_400_000);
    return d.getUTCDate();
  });

  return { dayOfWeek, minutesOfDay, weekDates };
}

export function TimeControlsCalendarView({
  rules,
  subGroups,
  members,
  readOnly,
  canEditRules,
  busyRuleId,
  onEditRule,
  onOpenWatchLog,
  onOpenAdjust,
  onOpenFreeze,
  onUnfreeze,
  onToggleEnabled,
  onCreateFromSlot,
}: TimeControlsCalendarViewProps) {
  const { terms } = useTerms();
  const effectiveCanEdit = canEditRules ?? !readOnly;
  const canOperate = !readOnly;

  const [displayMode, setDisplayMode] = useState<CalendarDisplayMode>("allowed");
  const [showDisabled, setShowDisabled] = useState(true);
  const [hiddenRuleIds, setHiddenRuleIds] = useState<Record<string, boolean>>({});
  const [selectedEvent, setSelectedEvent] = useState<{
    ruleId: string;
    day?: number;
    startMin?: number;
    endMin?: number;
    kind?: CalendarDisplayMode | "all_day";
  } | null>(null);
  const [clockTick, setClockTick] = useState(0);

  const scrollRef = useRef<HTMLDivElement | null>(null);
  const didInitialScroll = useRef(false);

  // Auto-scroll to 06:00 AM on first render so daytime/evening windows are immediately visible
  useEffect(() => {
    if (didInitialScroll.current || !scrollRef.current) return;
    didInitialScroll.current = true;
    scrollRef.current.scrollTop = 6 * HOUR_HEIGHT - 16;
  }, []);

  // Keep the live "Now" red indicator line moving every minute while tab is visible
  useEffect(() => {
    const tick = () => {
      if (document.visibilityState === "visible") {
        setClockTick((t) => t + 1);
      }
    };
    const id = window.setInterval(tick, 60_000);
    document.addEventListener("visibilitychange", tick);
    return () => {
      window.clearInterval(id);
      document.removeEventListener("visibilitychange", tick);
    };
  }, []);

  // Deterministic color assignment by rule order
  const paletteByRuleId = useMemo(() => {
    const map: Record<string, RuleColorPalette> = {};
    rules.forEach((r, idx) => {
      map[r.id] = RULE_PALETTES[idx % RULE_PALETTES.length];
    });
    return map;
  }, [rules]);

  // Display timezone (from first enabled rule, or first rule, or browser timezone)
  const { primaryTz, hasMixedTimezones } = useMemo(() => {
    const tzs = new Set(rules.map((r) => r.timezone || "UTC").filter(Boolean));
    const first =
      rules.find((r) => r.enabled && r.timezone)?.timezone ||
      rules[0]?.timezone ||
      Intl.DateTimeFormat().resolvedOptions().timeZone ||
      "UTC";
    return { primaryTz: first, hasMixedTimezones: tzs.size > 1 };
  }, [rules]);

  const nowInfo = useMemo(() => {
    void clockTick;
    return getNowInTimezone(primaryTz);
  }, [primaryTz, clockTick]);

  const visibleRules = useMemo(
    () =>
      rules.filter((r) => {
        if (!showDisabled && !r.enabled) return false;
        if (hiddenRuleIds[r.id]) return false;
        return true;
      }),
    [rules, showDisabled, hiddenRuleIds],
  );

  // Separate All-Day (24/7 budget-only OR currently frozen) vs Scheduled-Window rules
  const allDayRules = useMemo(
    () => visibleRules.filter((r) => (r.allowed_windows?.length ?? 0) === 0 || r.is_frozen),
    [visibleRules],
  );

  const scheduledRules = useMemo(
    () => visibleRules.filter((r) => (r.allowed_windows?.length ?? 0) > 0),
    [visibleRules],
  );

  const positionedByDay = useMemo(() => {
    const rawByDay: Record<number, RawEventSegment[]> = {
      0: [],
      1: [],
      2: [],
      3: [],
      4: [],
      5: [],
      6: [],
    };

    for (const rule of scheduledRules) {
      const palette = paletteByRuleId[rule.id] ?? RULE_PALETTES[0];
      const scope = resolveScopeText(rule, subGroups, members, terms);
      const dayIntervals = buildRuleDayIntervals(rule, displayMode);
      for (let d = 0; d < 7; d++) {
        dayIntervals[d].forEach(([startMin, endMin], idx) => {
          rawByDay[d].push({
            id: `${rule.id}-${displayMode}-${d}-${idx}`,
            rule,
            palette,
            day: d,
            startMin,
            endMin,
            kind: displayMode,
            scopeLabel: scope.shortLabel,
          });
        });
      }
    }

    const out: Record<number, PositionedEvent[]> = {
      0: [],
      1: [],
      2: [],
      3: [],
      4: [],
      5: [],
      6: [],
    };
    for (let d = 0; d < 7; d++) {
      out[d] = layoutDayEvents(rawByDay[d]);
    }
    return out;
  }, [scheduledRules, paletteByRuleId, subGroups, members, displayMode, terms]);

  const selectedRule = useMemo(
    () => (selectedEvent ? rules.find((r) => r.id === selectedEvent.ruleId) ?? null : null),
    [selectedEvent, rules],
  );

  useEffect(() => {
    if (selectedEvent && !selectedRule) {
      setSelectedEvent(null);
    }
  }, [selectedEvent, selectedRule]);

  function toggleRuleVisibility(ruleId: string) {
    setHiddenRuleIds((prev) => ({ ...prev, [ruleId]: !prev[ruleId] }));
  }

  function resetFilters() {
    setHiddenRuleIds({});
    setShowDisabled(true);
  }

  function handleSlotClick(day: number, hour: number) {
    if (!effectiveCanEdit) return;
    const startMin = hour * 60;
    const endMin = Math.min(23 * 60 + 59, startMin + 120);
    onCreateFromSlot({
      days: [day],
      start_time: formatMinToHHMM(startMin),
      end_time: formatMinToHHMM(endMin),
    });
  }

  const nowTopPx = (nowInfo.minutesOfDay / 60) * HOUR_HEIGHT;
  const anyHidden = !showDisabled || Object.values(hiddenRuleIds).some(Boolean);

  return (
    <div className="space-y-4">
      {/* Outlook-Style Calendar Controls & Rule Legend Bar */}
      <Card className="py-4">
        <CardContent className="space-y-3.5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            {/* Allowed vs Blocked Hours Mode */}
            <div className="flex flex-wrap items-center gap-2">
              <div className="border-border bg-secondary/40 inline-flex items-center rounded-lg border p-0.5">
                <button
                  type="button"
                  onClick={() => setDisplayMode("allowed")}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors",
                    displayMode === "allowed"
                      ? "bg-primary text-primary-foreground shadow-sm"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  <Sun className="h-3.5 w-3.5" />
                  Allowed Windows
                </button>
                <button
                  type="button"
                  onClick={() => setDisplayMode("blocked")}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-colors",
                    displayMode === "blocked"
                      ? "bg-destructive text-destructive-foreground shadow-sm"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  <Moon className="h-3.5 w-3.5" />
                  Curfew / Blocked Hours
                </button>
              </div>

              <Badge variant="outline" className="text-muted-foreground font-normal">
                <Clock className="h-3 w-3" />
                {primaryTz}
                {hasMixedTimezones ? " (+ others)" : ""}
              </Badge>
            </div>

            {/* Right controls: Show Disabled toggle (Switch on LEFT of label) + jump to 6am / now */}
            <div className="flex flex-wrap items-center gap-3">
              <div className="flex items-center gap-2">
                <Switch
                  id="cal-show-disabled"
                  checked={showDisabled}
                  onCheckedChange={setShowDisabled}
                />
                <Label
                  htmlFor="cal-show-disabled"
                  className="text-muted-foreground cursor-pointer text-xs font-normal"
                >
                  Show disabled rules
                </Label>
              </div>

              <Button
                size="xs"
                variant="outline"
                onClick={() => {
                  if (!scrollRef.current) return;
                  const target = Math.max(0, nowTopPx - 180);
                  scrollRef.current.scrollTo({ top: target, behavior: "smooth" });
                }}
              >
                <CalendarDays className="h-3.5 w-3.5" />
                Jump to Now
              </Button>
            </div>
          </div>

          {/* Interactive Rule Filter Legend Chips */}
          <div className="border-border/60 flex flex-wrap items-center gap-2 border-t pt-3">
            <span className="text-muted-foreground inline-flex items-center gap-1 text-[0.7rem] font-semibold tracking-wide uppercase">
              <Eye className="h-3 w-3" />
              Rules:
            </span>
            {rules.map((rule) => {
              const palette = paletteByRuleId[rule.id] ?? RULE_PALETTES[0];
              const isHidden = Boolean(hiddenRuleIds[rule.id]) || (!showDisabled && !rule.enabled);
              const scope = resolveScopeText(rule, subGroups, members, terms);
              const isAllDayOnly = (rule.allowed_windows?.length ?? 0) === 0;
              const devFilter = getDeviceFilterSummary(rule);
              const DevIcon = devFilter?.icon;
              return (
                <button
                  key={rule.id}
                  type="button"
                  onClick={() => {
                    if (!showDisabled && !rule.enabled) {
                      setShowDisabled(true);
                      setHiddenRuleIds((prev) => ({ ...prev, [rule.id]: false }));
                    } else {
                      toggleRuleVisibility(rule.id);
                    }
                  }}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs transition-all",
                    isHidden
                      ? "border-border/60 bg-surface/40 text-muted-foreground opacity-55 line-through"
                      : palette.chipActive,
                    !rule.enabled && !isHidden && "border-dashed",
                  )}
                  title={`Click to ${isHidden ? "show" : "hide"} "${rule.name}" on the calendar${devFilter ? ` · Device filter: ${devFilter.fullLabel}` : ""}`}
                >
                  <span className={cn("h-2 w-2 shrink-0 rounded-full", palette.dot)} />
                  <span className="font-medium">{rule.name}</span>
                  <span className="opacity-75">· {scope.shortLabel}</span>
                  {devFilter && DevIcon && (
                    <span className="inline-flex items-center gap-1 rounded bg-black/20 px-1.5 py-0.5 text-[0.625rem]">
                      <DevIcon className="h-2.5 w-2.5 shrink-0" />
                      {devFilter.shortTag}
                    </span>
                  )}
                  {isAllDayOnly && (
                    <span className="rounded bg-black/20 px-1 py-0.5 text-[0.625rem]">24/7</span>
                  )}
                  {!rule.enabled && (
                    <span className="rounded bg-black/20 px-1 py-0.5 text-[0.625rem]">Off</span>
                  )}
                </button>
              );
            })}
            {anyHidden && (
              <Button
                size="xs"
                variant="ghost"
                onClick={resetFilters}
                className="text-xs"
              >
                Show all
              </Button>
            )}
          </div>
        </CardContent>
      </Card>

      {/* Main Outlook-Style Weekly Grid */}
      <Card className="overflow-hidden py-0">
        <div className="overflow-x-auto">
          <div className="min-w-[780px]">
            {/* Sticky Day Column Headers */}
            <div className="border-border bg-card/95 grid grid-cols-[64px_repeat(7,minmax(0,1fr))] border-b">
              <div className="border-border/70 text-muted-foreground flex flex-col items-center justify-center border-r px-1 py-2.5 text-[0.65rem] font-medium uppercase">
                <span>Week</span>
              </div>
              {DAY_HEADERS.map((d, idx) => {
                const isToday = d.day === nowInfo.dayOfWeek;
                const dayCount = positionedByDay[d.day]?.length ?? 0;
                return (
                  <div
                    key={d.day}
                    className={cn(
                      "border-border/70 flex flex-col items-center justify-center border-r px-2 py-2.5 last:border-r-0",
                      isToday && "bg-primary/10",
                    )}
                  >
                    <div className="flex items-center gap-1.5">
                      <span
                        className={cn(
                          "text-xs font-semibold tracking-wide uppercase",
                          isToday ? "text-primary" : "text-muted-foreground",
                        )}
                      >
                        {d.short}
                      </span>
                      <span
                        className={cn(
                          "inline-flex h-6 min-w-6 items-center justify-center rounded-full px-1.5 text-xs font-bold tabular-nums",
                          isToday
                            ? "bg-primary text-primary-foreground"
                            : "text-foreground",
                        )}
                      >
                        {nowInfo.weekDates[idx]}
                      </span>
                    </div>
                    <span className="text-muted-foreground mt-0.5 text-[0.65rem] tabular-nums">
                      {dayCount} {dayCount === 1 ? "block" : "blocks"}
                    </span>
                  </div>
                );
              })}
            </div>

            {/* Outlook "All-Day / 24-Hour Budget & Freeze" Strip */}
            {allDayRules.length > 0 && (
              <div className="border-border bg-surface/50 grid grid-cols-[64px_1fr] border-b">
                <div className="border-border/70 text-muted-foreground flex items-center justify-center border-r px-1 py-2 text-center text-[0.625rem] font-semibold tracking-wide uppercase">
                  All Day
                </div>
                <div className="space-y-1.5 p-2">
                  {allDayRules.map((rule) => {
                    const palette = paletteByRuleId[rule.id] ?? RULE_PALETTES[0];
                    const scope = resolveScopeText(rule, subGroups, members, terms);
                    const devFilter = getDeviceFilterSummary(rule);
                    const DevIcon = devFilter?.icon;
                    const hasDaily =
                      rule.daily_limit_minutes > 0 ||
                      rule.weekend_limit_minutes > 0 ||
                      rule.effective_today_limit_minutes > 0;
                    const budgetText = hasDaily
                      ? `Today ${formatMinutes(rule.used_today_minutes)} / ${formatMinutes(rule.effective_today_limit_minutes)}`
                      : rule.weekly_limit_minutes > 0
                        ? `Week ${formatMinutes(rule.used_week_minutes)} / ${formatMinutes(rule.weekly_limit_minutes)}`
                        : "24/7 Open";
                    return (
                      <button
                        key={`allday-${rule.id}`}
                        type="button"
                        onClick={() =>
                          setSelectedEvent({
                            ruleId: rule.id,
                            kind: "all_day",
                          })
                        }
                        title={
                          devFilter
                            ? `${rule.name} · ${scope.fullLabel} · Device filter: ${devFilter.fullLabel}`
                            : `${rule.name} · ${scope.fullLabel}`
                        }
                        className={cn(
                          "flex w-full flex-wrap items-center justify-between gap-2 rounded-md border border-l-[3px] px-2.5 py-1.5 text-left text-xs transition-colors",
                          rule.is_frozen
                            ? "border-info/45 border-l-info bg-info/15 text-info-label hover:bg-info/22"
                            : cn(
                                palette.blockBg,
                                palette.blockBorder,
                                palette.blockRail,
                                palette.blockText,
                              ),
                          !rule.enabled && "border-dashed opacity-65",
                        )}
                      >
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          {rule.is_frozen ? (
                            <Snowflake className="h-3.5 w-3.5 shrink-0" />
                          ) : (
                            <Timer className="h-3.5 w-3.5 shrink-0 opacity-85" />
                          )}
                          <span className="truncate font-semibold">{rule.name}</span>
                          <span className="opacity-75">· {scope.shortLabel}</span>
                          {devFilter && DevIcon && (
                            <span className="inline-flex items-center gap-1 rounded bg-black/25 px-1.5 py-0.5 text-[0.625rem] font-medium">
                              <DevIcon className="h-2.5 w-2.5 shrink-0" />
                              {devFilter.shortTag}
                            </span>
                          )}
                          {rule.is_frozen && (
                            <Badge variant="info" className="h-4 px-1.5 text-[0.625rem]">
                              Frozen{rule.freeze_reason ? ` — ${rule.freeze_reason}` : ""}
                            </Badge>
                          )}
                          {(rule.allowed_windows?.length ?? 0) === 0 && !rule.is_frozen && (
                            <span className="rounded bg-black/20 px-1.5 py-0.5 text-[0.65rem] opacity-90">
                              24/7 Budget Rule
                            </span>
                          )}
                        </div>
                        <span className="shrink-0 font-medium tabular-nums opacity-90">
                          {budgetText}
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}

            {/* Scrollable 24-Hour Outlook Time Grid */}
            <div className="relative">
              {visibleRules.length === 0 && (
                <div className="bg-background/75 absolute inset-0 z-30 flex items-center justify-center p-6 backdrop-blur-[1px]">
                  <div className="border-border bg-card flex max-w-sm flex-col items-center gap-3 rounded-xl border p-6 text-center shadow-md">
                    <Eye className="text-muted-foreground h-6 w-6" />
                    <div className="space-y-1">
                      <div className="text-sm font-semibold">All time rules are hidden</div>
                      <p className="text-muted-foreground text-xs">
                        Adjust the legend filters above or reset filters to show your rules on the
                        calendar.
                      </p>
                    </div>
                    <Button size="sm" variant="secondary" onClick={resetFilters}>
                      Reset filters
                    </Button>
                  </div>
                </div>
              )}
              <div
                ref={scrollRef}
                className="relative max-h-[640px] overflow-y-auto"
              >
              <div
                className="grid grid-cols-[64px_repeat(7,minmax(0,1fr))]"
                style={{ height: `${TOTAL_GRID_HEIGHT}px` }}
              >
                {/* Time Gutter Column */}
                <div className="border-border/70 bg-card/50 relative border-r select-none">
                  {HOURS.map((hour) => (
                    <div
                      key={`axis-${hour}`}
                      className="text-muted-foreground absolute right-2 text-[0.65rem] font-medium tabular-nums"
                      style={{
                        top: hour === 0 ? "2px" : `${hour * HOUR_HEIGHT - 7}px`,
                      }}
                    >
                      {formatHourAxis(hour)}
                    </div>
                  ))}
                </div>

                {/* 7 Day Columns */}
                {DAY_HEADERS.map((d) => {
                  const isToday = d.day === nowInfo.dayOfWeek;
                  const events = positionedByDay[d.day] ?? [];

                  return (
                    <div
                      key={`col-${d.day}`}
                      className={cn(
                        "border-border/70 relative border-r last:border-r-0",
                        isToday && "bg-primary/[0.03]",
                      )}
                    >
                      {/* Hourly clickable background slots + half-hour lines */}
                      {HOURS.map((hour) => (
                        <div
                          key={`slot-${d.day}-${hour}`}
                          onClick={() => handleSlotClick(d.day, hour)}
                          title={
                            !effectiveCanEdit
                              ? undefined
                              : `Click to create a new Time Rule on ${d.full} at ${formatHourAxis(hour)}`
                          }
                          className={cn(
                            "border-border/45 group absolute inset-x-0 border-t",
                            effectiveCanEdit &&
                              "hover:bg-primary/[0.06] cursor-pointer transition-colors",
                          )}
                          style={{
                            top: `${hour * HOUR_HEIGHT}px`,
                            height: `${HOUR_HEIGHT}px`,
                          }}
                        >
                          {/* Subtle 30-min hairline */}
                          <div className="border-border/20 pointer-events-none absolute inset-x-0 top-1/2 border-t border-dashed" />
                          {effectiveCanEdit && (
                            <span className="text-primary/70 pointer-events-none absolute top-1 right-1.5 hidden items-center gap-0.5 text-[0.6rem] font-medium group-hover:inline-flex">
                              <Plus className="h-2.5 w-2.5" />
                              Add
                            </span>
                          )}
                        </div>
                      ))}

                      {/* Positioned Outlook Meeting Blocks */}
                      {events.map((ev) => {
                        const topPx = (ev.startMin / 60) * HOUR_HEIGHT;
                        const rawHeight = ((ev.endMin - ev.startMin) / 60) * HOUR_HEIGHT;
                        const heightPx = Math.min(
                          Math.max(22, rawHeight - 2),
                          Math.max(18, TOTAL_GRID_HEIGHT - topPx - 1),
                        );
                        const widthPct = 100 / ev.totalLanes;
                        const leftPct = ev.lane * widthPct;
                        const isBlockedView = ev.kind === "blocked";
                        const isTranscodeOnly = ev.rule.enforcement_mode === "transcode_only";
                        const devFilter = getDeviceFilterSummary(ev.rule);
                        const DevIcon = devFilter?.icon;
                        const showScopeRow = heightPx >= 52;
                        const showMetaRow = heightPx >= 84;
                        const hasDailyCap =
                          ev.rule.daily_limit_minutes > 0 ||
                          ev.rule.weekend_limit_minutes > 0 ||
                          ev.rule.effective_today_limit_minutes > 0;

                        return (
                          <button
                            key={ev.id}
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              setSelectedEvent({
                                ruleId: ev.rule.id,
                                day: ev.day,
                                startMin: ev.startMin,
                                endMin: ev.endMin,
                                kind: ev.kind,
                              });
                            }}
                            style={{
                              top: `${topPx + 1}px`,
                              height: `${heightPx}px`,
                              left: `calc(${leftPct}% + 2px)`,
                              width: `calc(${widthPct}% - 4px)`,
                            }}
                            title={`${ev.rule.name} (${ev.scopeLabel})${devFilter ? ` · ${devFilter.fullLabel}` : ""} · ${formatMinTo12h(ev.startMin)} – ${formatMinTo12h(ev.endMin, true)}`}
                            className={cn(
                              "focus-visible:ring-ring absolute z-10 flex flex-col overflow-hidden rounded-md border border-l-[3px] px-2 py-1 text-left shadow-xs transition-all focus-visible:ring-2 focus-visible:outline-none",
                              isBlockedView
                                ? cn(
                                    ev.palette.blockedBg,
                                    "border-destructive/35",
                                    ev.palette.blockedRail,
                                    "text-foreground",
                                  )
                                : cn(
                                    ev.palette.blockBg,
                                    ev.palette.blockBorder,
                                    ev.palette.blockRail,
                                    ev.palette.blockText,
                                  ),
                              !ev.rule.enabled && "border-dashed opacity-65",
                              ev.rule.is_frozen && "ring-info/60 ring-1",
                            )}
                          >
                            {/* Title Line */}
                            <div className="flex items-center gap-1 leading-tight">
                              {isBlockedView ? (
                                isTranscodeOnly ? (
                                  <Zap className="text-info-label h-3 w-3 shrink-0" />
                                ) : (
                                  <Moon className="text-destructive-label h-3 w-3 shrink-0" />
                                )
                              ) : isTranscodeOnly ? (
                                <Zap className="h-3 w-3 shrink-0 opacity-85" />
                              ) : null}
                              <span className="truncate text-[0.72rem] font-semibold">
                                {ev.rule.name}
                              </span>
                            </div>

                            {/* Time Range */}
                            {heightPx >= 34 && (
                              <div className="mt-0.5 truncate text-[0.65rem] tabular-nums opacity-85">
                                {formatMinTo12h(ev.startMin)} – {formatMinTo12h(ev.endMin, true)}
                              </div>
                            )}

                            {/* Scope, Device Filter & Mode badges */}
                            {showScopeRow && (
                              <div className="mt-1 flex flex-wrap items-center gap-1 overflow-hidden">
                                <span className="truncate rounded bg-black/25 px-1.5 py-0.5 text-[0.625rem] font-medium">
                                  {ev.scopeLabel}
                                </span>
                                {devFilter && DevIcon && (
                                  <span className="inline-flex max-w-full items-center gap-0.5 truncate rounded bg-black/30 px-1.5 py-0.5 text-[0.6rem] font-medium">
                                    <DevIcon className="h-2.5 w-2.5 shrink-0" />
                                    <span className="truncate">{devFilter.shortTag}</span>
                                  </span>
                                )}
                                {isBlockedView && (
                                  <span className="bg-destructive/25 text-destructive-label rounded px-1.5 py-0.5 text-[0.6rem] font-semibold">
                                    {isTranscodeOnly ? "No Transcodes" : "Curfew"}
                                  </span>
                                )}
                                {!ev.rule.enabled && (
                                  <span className="rounded bg-black/30 px-1 py-0.5 text-[0.6rem]">
                                    Disabled
                                  </span>
                                )}
                              </div>
                            )}

                            {/* Budget / Grace detail when tall enough */}
                            {showMetaRow && (
                              <div className="mt-auto truncate pt-1 text-[0.625rem] tabular-nums opacity-75">
                                {hasDailyCap
                                  ? `${formatMinutes(ev.rule.daily_limit_minutes)} wkday${
                                      ev.rule.weekend_limit_minutes > 0
                                        ? ` · ${formatMinutes(ev.rule.weekend_limit_minutes)} wknd`
                                        : ""
                                    }`
                                  : isTranscodeOnly
                                    ? "Direct Play allowed"
                                    : "Schedule curfew"}
                                {ev.rule.finish_episode_grace_minutes > 0
                                  ? ` · ${ev.rule.finish_episode_grace_minutes}m grace`
                                  : ""}
                              </div>
                            )}
                          </button>
                        );
                      })}

                      {/* Live Current Time "Now" Indicator Line on Today */}
                      {isToday && (
                        <div
                          className="pointer-events-none absolute inset-x-0 z-20 flex items-center"
                          style={{ top: `${nowTopPx}px` }}
                        >
                          <span className="bg-destructive -ml-1.5 h-2.5 w-2.5 shrink-0 rounded-full shadow-sm" />
                          <div className="bg-destructive h-[2px] w-full shadow-xs" />
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
              </div>
            </div>
          </div>
        </div>

        {/* Helpful Calendar Footer Hint */}
        <div className="border-border bg-surface/40 text-muted-foreground flex flex-wrap items-center justify-between gap-2 border-t px-4 py-2.5 text-xs">
          <span>
            {effectiveCanEdit
              ? "Click any scheduled block to inspect usage, open Watch Log, freeze, or edit the rule. Click an empty hour slot to create a new Time Rule starting at that time."
              : "Click any scheduled block to inspect usage, open Watch Log, adjust time, or freeze playback."}
          </span>
          <span className="inline-flex items-center gap-1.5 tabular-nums">
            <span className="bg-destructive inline-block h-2 w-2 rounded-full" />
            Now ({DAY_HEADERS[nowInfo.dayOfWeek]?.short} {formatMinTo12h(nowInfo.minutesOfDay)})
          </span>
        </div>
      </Card>

      {/* Outlook Event Inspector Modal (does not close on outside click via DialogContent) */}
      <Dialog
        open={selectedRule !== null}
        onOpenChange={(open) => {
          if (!open) setSelectedEvent(null);
        }}
      >
        {selectedRule && (
          <DialogContent className="sm:max-w-xl">
            {(() => {
              const scope = resolveScopeText(selectedRule, subGroups, members, terms);
              const ScopeIcon = scope.icon;
              const statusMeta = ruleStatusBadgeMeta(selectedRule);
              const StatusIcon = statusMeta.icon;
              const devFilter = getDeviceFilterSummary(selectedRule);
              const DevIcon = devFilter?.icon;
              const palette = paletteByRuleId[selectedRule.id] ?? RULE_PALETTES[0];
              const isBusy = busyRuleId === selectedRule.id;
              const hasDailyCap =
                selectedRule.daily_limit_minutes > 0 ||
                selectedRule.weekend_limit_minutes > 0 ||
                selectedRule.effective_today_limit_minutes > 0;
              const hasAnyTimeCap = hasDailyCap || selectedRule.weekly_limit_minutes > 0;
              const dailyPct = hasDailyCap
                ? selectedRule.effective_today_limit_minutes > 0
                  ? pct(selectedRule.used_today_minutes, selectedRule.effective_today_limit_minutes)
                  : 100
                : 0;
              const milestones = [...(selectedRule.warn_milestones_minutes ?? [])].sort(
                (a, b) => b - a,
              );

              return (
                <>
                  <DialogHeader>
                    <DialogTitle className="flex flex-wrap items-center gap-2">
                      <span className={cn("h-3 w-3 shrink-0 rounded-full", palette.dot)} />
                      <span>{selectedRule.name}</span>
                      <Badge variant={statusMeta.variant}>
                        <StatusIcon className="h-3 w-3" />
                        {statusMeta.label}
                      </Badge>
                    </DialogTitle>
                    <DialogDescription className="flex flex-wrap items-center gap-2 pt-1">
                      <Badge variant="secondary">
                        <ScopeIcon className="h-3 w-3" />
                        {scope.fullLabel}
                      </Badge>
                      {selectedRule.enforcement_mode === "transcode_only" && (
                        <Badge variant="info">
                          <Zap className="h-3 w-3" />
                          Direct Play Only
                        </Badge>
                      )}
                      {devFilter && DevIcon && (
                        <Badge variant={devFilter.mode === "exclude" ? "warning" : "outline"}>
                          <DevIcon className="h-3 w-3" />
                          {devFilter.fullLabel}
                        </Badge>
                      )}
                      <Badge variant="outline" className="font-normal">
                        {selectedRule.timezone || "UTC"}
                      </Badge>
                    </DialogDescription>
                  </DialogHeader>

                  <div className="space-y-4">
                    {/* Selected Calendar Block Highlight */}
                    {selectedEvent &&
                      selectedEvent.kind !== "all_day" &&
                      selectedEvent.day !== undefined &&
                      selectedEvent.startMin !== undefined &&
                      selectedEvent.endMin !== undefined && (
                        <div className="border-border bg-surface/60 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3.5 py-2.5 text-xs">
                          <div className="flex items-center gap-2">
                            {selectedEvent.kind === "blocked" ? (
                              <Moon className="text-destructive-label h-4 w-4 shrink-0" />
                            ) : (
                              <Sun className="text-success-label h-4 w-4 shrink-0" />
                            )}
                            <div>
                              <div className="font-semibold text-foreground">
                                {DAY_HEADERS[selectedEvent.day]?.full} ·{" "}
                                {formatMinTo12h(selectedEvent.startMin)} –{" "}
                                {formatMinTo12h(selectedEvent.endMin, true)}
                              </div>
                              <div className="text-muted-foreground">
                                {selectedEvent.kind === "blocked"
                                  ? selectedRule.enforcement_mode === "transcode_only"
                                    ? "Transcoding paused during this curfew window (Direct Play allowed)"
                                    : "Playback blocked during this curfew window"
                                  : "Allowed viewing window"}
                              </div>
                            </div>
                          </div>
                          <span className="text-muted-foreground font-medium tabular-nums">
                            {formatMinutes(selectedEvent.endMin - selectedEvent.startMin)}
                          </span>
                        </div>
                      )}

                    {/* All Configured Windows */}
                    <div className="space-y-1.5">
                      <div className="text-muted-foreground text-[0.7rem] font-semibold tracking-wide uppercase">
                        Weekly Schedule Windows
                      </div>
                      {(selectedRule.allowed_windows?.length ?? 0) === 0 ? (
                        <p className="text-muted-foreground text-xs">
                          24/7 Open — enforced by watch-time budget only.
                        </p>
                      ) : (
                        <div className="flex flex-wrap gap-1.5">
                          {(selectedRule.allowed_windows ?? []).map((w, i) => (
                            <Badge key={i} variant="outline" className="font-normal tabular-nums">
                              {formatScheduleWindow(w)}
                            </Badge>
                          ))}
                        </div>
                      )}
                      {selectedRule.next_window_change && (
                        <p className="text-muted-foreground text-xs">
                          {selectedRule.next_window_change}
                        </p>
                      )}
                    </div>

                    {/* Today's Watch-Time Budget */}
                    <div className="border-border/70 bg-surface/50 space-y-2 rounded-lg border p-3.5">
                      <div className="flex items-center justify-between text-xs">
                        <span className="text-muted-foreground font-semibold tracking-wide uppercase">
                          Today&apos;s Watch Time
                        </span>
                        <span className="font-semibold tabular-nums">
                          {hasDailyCap
                            ? `${formatMinutes(selectedRule.used_today_minutes)} / ${formatMinutes(selectedRule.effective_today_limit_minutes)}`
                            : `${formatMinutes(selectedRule.used_today_minutes)} watched (no daily cap)`}
                        </span>
                      </div>
                      {hasDailyCap && (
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
                      )}
                      <div className="text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 text-xs">
                        <span className="inline-flex items-center gap-1">
                          <Bell className="h-3 w-3" />
                          {milestones.length > 0
                            ? `Warn at ${milestones.map((m) => `${m}m`).join(", ")}`
                            : "No pre-stop warnings"}
                        </span>
                        <span>·</span>
                        <span>
                          {selectedRule.finish_episode_grace_minutes > 0
                            ? `Finish current title grace: ${selectedRule.finish_episode_grace_minutes}m`
                            : "Hard stop at cutoff"}
                        </span>
                      </div>
                    </div>

                    {/* Active Freeze Banner if frozen */}
                    {selectedRule.is_frozen && (
                      <div className="border-info/35 bg-info/10 text-info-label flex items-center gap-2 rounded-lg border px-3 py-2 text-xs">
                        <Snowflake className="h-4 w-4 shrink-0" />
                        <span>
                          <strong>Frozen</strong>
                          {selectedRule.freeze_reason ? ` — ${selectedRule.freeze_reason}` : ""}
                          {" · "}
                          {formatFrozenUntil(selectedRule.frozen_until)}
                        </span>
                      </div>
                    )}

                    {/* Enable / Disable quick switch (Switch on LEFT of label) */}
                    {effectiveCanEdit && (
                      <div className="border-border/60 flex items-center gap-2.5 border-t pt-3">
                        <Switch
                          id="cal-inspector-enabled"
                          checked={selectedRule.enabled}
                          disabled={isBusy}
                          onCheckedChange={(checked) =>
                            void onToggleEnabled(selectedRule, checked)
                          }
                        />
                        <Label
                          htmlFor="cal-inspector-enabled"
                          className="cursor-pointer text-xs font-medium"
                        >
                          Rule enabled
                        </Label>
                      </div>
                    )}
                  </div>

                  <DialogFooter className="flex flex-wrap items-center justify-between gap-2 sm:justify-between">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => {
                          const target = selectedRule;
                          setSelectedEvent(null);
                          onOpenWatchLog(target);
                        }}
                      >
                        <ScrollText className="h-3.5 w-3.5" />
                        Watch Log
                      </Button>
                      {canOperate && hasAnyTimeCap && (
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => {
                            const target = selectedRule;
                            setSelectedEvent(null);
                            onOpenAdjust(target);
                          }}
                        >
                          <SlidersHorizontal className="h-3.5 w-3.5" />
                          Adjust / Note
                        </Button>
                      )}
                      {canOperate &&
                        (selectedRule.is_frozen ? (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={isBusy}
                            onClick={() => void onUnfreeze(selectedRule)}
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
                              const target = selectedRule;
                              setSelectedEvent(null);
                              onOpenFreeze(target);
                            }}
                          >
                            <Snowflake className="h-3.5 w-3.5" />
                            Freeze
                          </Button>
                        ))}
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => setSelectedEvent(null)}
                      >
                        Close
                      </Button>
                      {effectiveCanEdit && (
                        <Button
                          size="sm"
                          onClick={() => {
                            const target = selectedRule;
                            setSelectedEvent(null);
                            onEditRule(target);
                          }}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                          Edit Rule
                        </Button>
                      )}
                    </div>
                  </DialogFooter>
                </>
              );
            })()}
          </DialogContent>
        )}
      </Dialog>
    </div>
  );
}
