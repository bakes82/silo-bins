import {
  AlertTriangle,
  CheckCircle2,
  Clock,
  Info,
  Loader2,
  Moon,
  Shield,
  Sparkles,
  User,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage, isAbortError } from "@/api";
import { EffectivePolicyCard } from "@/components/EffectivePolicyCard";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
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
import { Switch } from "@/components/ui/switch";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  BinMemberProfileOption,
  BinMemberView,
  FamilyRoutine,
  FamilyRoutineInput,
  FamilyRoutinePreviewResult,
} from "@/types";

interface SimpleRoutineDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  members: BinMemberView[];
  editingRoutine: FamilyRoutine | null;
  defaultTimezone?: string;
  onSaved: (saved: FamilyRoutine) => Promise<void> | void;
}

const WEEKDAYS: ReadonlyArray<{ day: number; label: string }> = [
  { day: 0, label: "Sun" },
  { day: 1, label: "Mon" },
  { day: 2, label: "Tue" },
  { day: 3, label: "Wed" },
  { day: 4, label: "Thu" },
  { day: 5, label: "Fri" },
  { day: 6, label: "Sat" },
];

const ALLOWANCE_PRESETS = [
  { minutes: 60, label: "1h" },
  { minutes: 90, label: "1h 30m" },
  { minutes: 120, label: "2h" },
  { minutes: 180, label: "3h" },
] as const;

const COMMON_TIMEZONES = [
  "America/New_York",
  "America/Chicago",
  "America/Denver",
  "America/Los_Angeles",
  "America/Phoenix",
  "America/Anchorage",
  "Pacific/Honolulu",
  "America/Toronto",
  "Europe/London",
  "Europe/Paris",
  "Europe/Berlin",
  "Australia/Sydney",
  "UTC",
] as const;

function guessBrowserTimezone(): string {
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (tz) return tz;
  } catch {
    // ignore
  }
  return "America/New_York";
}

interface SelectablePerson {
  key: string; // "profile:<pid>" or "user:<uid>"
  user_id: number;
  profile_id: string;
  display_name: string;
  account_name: string;
  is_child: boolean;
  shared_account: boolean;
}

export function SimpleRoutineDialog({
  open,
  onOpenChange,
  binId,
  members,
  editingRoutine,
  defaultTimezone,
  onSaved,
}: SimpleRoutineDialogProps) {
  const { terms } = useTerms();
  const [profiles, setProfiles] = useState<BinMemberProfileOption[]>([]);
  const [loadingProfiles, setLoadingProfiles] = useState(false);

  const [name, setName] = useState("Weeknight Schedule");
  const [enabled, setEnabled] = useState(true);
  const [timezone, setTimezone] = useState(defaultTimezone || guessBrowserTimezone());
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [schoolNights, setSchoolNights] = useState<number[]>([0, 1, 2, 3, 4]);

  const [useBedtime, setUseBedtime] = useState(true);
  const [wakeTime, setWakeTime] = useState("07:00");
  const [schoolBedtime, setSchoolBedtime] = useState("20:30");
  const [differentWeekendBedtime, setDifferentWeekendBedtime] = useState(true);
  const [weekendBedtime, setWeekendBedtime] = useState("22:00");

  const [useAllowance, setUseAllowance] = useState(true);
  const [dailyLimitMinutes, setDailyLimitMinutes] = useState(120);
  const [weekendLimitMinutes, setWeekendLimitMinutes] = useState(180);

  const [previewDate, setPreviewDate] = useState("");
  const [previewTime, setPreviewTime] = useState("");
  const [preview, setPreview] = useState<FamilyRoutinePreviewResult | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const previewAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    if (!open) return;
    let active = true;
    setLoadingProfiles(true);
    api
      .listBinMemberProfiles(binId)
      .then((items) => {
        if (active) setProfiles(items);
      })
      .catch(() => {
        if (active) setProfiles([]);
      })
      .finally(() => {
        if (active) setLoadingProfiles(false);
      });
    return () => {
      active = false;
    };
  }, [open, binId]);

  const peopleOptions = useMemo<SelectablePerson[]>(() => {
    const profileCountByUser = new Map<number, number>();
    for (const p of profiles) {
      profileCountByUser.set(p.user_id, (profileCountByUser.get(p.user_id) ?? 0) + 1);
    }
    const out: SelectablePerson[] = [];
    const coveredUsers = new Set<number>();

    for (const p of profiles) {
      coveredUsers.add(p.user_id);
      const shared = (profileCountByUser.get(p.user_id) ?? 0) > 1;
      out.push({
        key: `profile:${p.profile_id}`,
        user_id: p.user_id,
        profile_id: p.profile_id,
        display_name: p.profile_name || p.username,
        account_name: p.username,
        is_child: p.is_child,
        shared_account: shared,
      });
    }

    for (const m of members) {
      const uid = Number(m.id);
      if (!Number.isFinite(uid) || uid <= 0 || coveredUsers.has(uid)) continue;
      out.push({
        key: `user:${uid}`,
        user_id: uid,
        profile_id: "",
        display_name: m.username,
        account_name: m.username,
        is_child: false,
        shared_account: false,
      });
    }

    // Sort children first for calm family setup, while keeping adults selectable explicitly.
    return out.sort((a, b) => {
      if (a.is_child !== b.is_child) return a.is_child ? -1 : 1;
      return a.display_name.localeCompare(b.display_name);
    });
  }, [profiles, members]);

  // Hydrate dialog state whenever opened
  useEffect(() => {
    if (!open) return;
    setPreview(null);
    setPreviewError(null);
    setPreviewDate("");
    setPreviewTime("");

    if (editingRoutine) {
      setName(editingRoutine.name || "Weeknight Schedule");
      setEnabled(editingRoutine.enabled);
      setTimezone(editingRoutine.timezone || defaultTimezone || guessBrowserTimezone());
      const keys = (editingRoutine.targets ?? []).map((t) =>
        t.profile_id ? `profile:${t.profile_id}` : `user:${t.user_id}`,
      );
      setSelectedKeys(keys);
      setSchoolNights(
        editingRoutine.school_nights && editingRoutine.school_nights.length > 0
          ? [...editingRoutine.school_nights]
          : [0, 1, 2, 3, 4],
      );
      const hasBed = Boolean(editingRoutine.school_bedtime || editingRoutine.weekend_bedtime);
      setUseBedtime(hasBed);
      setWakeTime(editingRoutine.wake_time || "07:00");
      setSchoolBedtime(editingRoutine.school_bedtime || "20:30");
      const diffWknd =
        Boolean(editingRoutine.weekend_bedtime) &&
        editingRoutine.weekend_bedtime !== editingRoutine.school_bedtime;
      setDifferentWeekendBedtime(diffWknd);
      setWeekendBedtime(editingRoutine.weekend_bedtime || "22:00");

      const hasAllow =
        (editingRoutine.daily_limit_minutes ?? 0) > 0 ||
        (editingRoutine.weekend_limit_minutes ?? 0) > 0;
      setUseAllowance(hasAllow);
      setDailyLimitMinutes(editingRoutine.daily_limit_minutes || 120);
      setWeekendLimitMinutes(editingRoutine.weekend_limit_minutes || 0);
    } else {
      setName("Weeknight Schedule");
      setEnabled(true);
      setTimezone(defaultTimezone || guessBrowserTimezone());
      setSchoolNights([0, 1, 2, 3, 4]);
      setUseBedtime(true);
      setWakeTime("07:00");
      setSchoolBedtime("20:30");
      setDifferentWeekendBedtime(true);
      setWeekendBedtime("22:00");
      setUseAllowance(true);
      setDailyLimitMinutes(120);
      setWeekendLimitMinutes(180);
      setSelectedKeys([]);
    }
  }, [open, editingRoutine, defaultTimezone]);

  // Pre-select ONLY child profiles for a new routine once profiles finish loading
  // (never pre-select adults!).
  useEffect(() => {
    if (!open || editingRoutine || selectedKeys.length > 0 || peopleOptions.length === 0) return;
    const childKeys = peopleOptions.filter((p) => p.is_child).map((p) => p.key);
    if (childKeys.length > 0) {
      setSelectedKeys(childKeys);
    }
  }, [open, editingRoutine, selectedKeys.length, peopleOptions]);

  const timezoneOptions = useMemo(() => {
    const list: string[] = [...COMMON_TIMEZONES];
    if (timezone && !list.includes(timezone)) {
      list.unshift(timezone);
    }
    return list;
  }, [timezone]);

  const buildPayload = useMemo((): FamilyRoutineInput | null => {
    const selectedPeople = peopleOptions.filter((p) => selectedKeys.includes(p.key));
    if (selectedPeople.length === 0) return null;
    if (!useBedtime && !useAllowance) return null;

    return {
      name: name.trim() || "Quick Schedule",
      enabled,
      timezone: timezone.trim() || "UTC",
      targets: selectedPeople.map((p) => ({
        user_id: p.user_id,
        profile_id: p.profile_id || undefined,
      })),
      school_nights: schoolNights.length > 0 ? schoolNights : [0, 1, 2, 3, 4],
      wake_time: useBedtime ? wakeTime : "07:00",
      school_bedtime: useBedtime ? schoolBedtime : "",
      weekend_bedtime: useBedtime
        ? differentWeekendBedtime
          ? weekendBedtime
          : schoolBedtime
        : "",
      daily_limit_minutes: useAllowance ? Math.max(0, dailyLimitMinutes) : 0,
      weekend_limit_minutes: useAllowance ? Math.max(0, weekendLimitMinutes) : 0,
      grace_minutes: 15,
    };
  }, [
    peopleOptions,
    selectedKeys,
    name,
    enabled,
    timezone,
    schoolNights,
    useBedtime,
    wakeTime,
    schoolBedtime,
    differentWeekendBedtime,
    weekendBedtime,
    useAllowance,
    dailyLimitMinutes,
    weekendLimitMinutes,
  ]);

  // Live debounced preview via POST /api/bins/{binId}/routines/preview
  useEffect(() => {
    if (!open) return;
    previewAbortRef.current?.abort();
    if (!buildPayload) {
      setPreview(null);
      setPreviewError(null);
      setPreviewLoading(false);
      return;
    }

    const timer = window.setTimeout(() => {
      const controller = new AbortController();
      previewAbortRef.current = controller;
      setPreviewLoading(true);
      setPreviewError(null);
      api
        .previewFamilyRoutine(
          binId,
          {
            routine: buildPayload,
            routine_id: editingRoutine?.id,
            date: previewDate.trim() || undefined,
            time: previewTime.trim() || undefined,
            timezone: buildPayload.timezone,
          },
          { signal: controller.signal },
        )
        .then((res) => {
          if (!controller.signal.aborted) {
            setPreview(res);
          }
        })
        .catch((err) => {
          if (!controller.signal.aborted && !isAbortError(err)) {
            setPreviewError(getErrorMessage(err, "Unable to preview schedule right now."));
          }
        })
        .finally(() => {
          if (!controller.signal.aborted) {
            setPreviewLoading(false);
          }
        });
    }, 220);

    return () => {
      window.clearTimeout(timer);
      previewAbortRef.current?.abort();
    };
  }, [open, binId, buildPayload, editingRoutine?.id, previewDate, previewTime]);

  function togglePerson(key: string) {
    setSelectedKeys((prev) =>
      prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key],
    );
  }

  function toggleSchoolNight(day: number) {
    setSchoolNights((prev) => {
      const next = prev.includes(day) ? prev.filter((d) => d !== day) : [...prev, day];
      return next.sort((a, b) => a - b);
    });
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!name.trim()) {
      toast.error("Please give this schedule a short name.");
      return;
    }
    if (!buildPayload) {
      toast.error("Select at least one member or profile and enable viewing hours or a daily limit.");
      return;
    }
    setSaving(true);
    try {
      const saved = editingRoutine
        ? await api.updateFamilyRoutine(binId, editingRoutine.id, buildPayload)
        : await api.createFamilyRoutine(binId, buildPayload);
      toast.success(
        editingRoutine
          ? `Updated schedule "${saved.name}".`
          : `Saved schedule "${saved.name}".`,
      );
      await onSaved(saved);
      onOpenChange(false);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save schedule."));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Sparkles className="text-primary h-5 w-5" />
            {editingRoutine ? `Edit ${terms.schedules}` : `Set Up ${terms.schedules}`}
          </DialogTitle>
          <DialogDescription>
            Choose which members or profiles this schedule applies to, set viewing hours and an
            optional daily limit, and review the plain-English summary before saving.
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-5">
          {/* Schedule Name + Timezone + Enabled */}
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="routine-name">Schedule name</Label>
              <Input
                id="routine-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. Weeknight Curfew"
                maxLength={80}
                required
              />
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="routine-tz">Schedule timezone</Label>
              <Select value={timezone} onValueChange={setTimezone}>
                <SelectTrigger id="routine-tz">
                  <SelectValue placeholder="Select timezone" />
                </SelectTrigger>
                <SelectContent>
                  {timezoneOptions.map((tz) => (
                    <SelectItem key={tz} value={tz}>
                      {tz}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className="flex items-center gap-2.5">
            <Switch id="routine-enabled" checked={enabled} onCheckedChange={setEnabled} />
            <Label htmlFor="routine-enabled" className="cursor-pointer">
              Schedule active
            </Label>
          </div>

          {/* Step 1: Who does this apply to? */}
          <div className="border-border bg-surface/40 flex flex-col gap-2.5 rounded-xl border p-3.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-semibold">1. Select members or profiles</span>
              <span className="text-muted-foreground text-xs">
                Unselected members stay unrestricted
              </span>
            </div>

            {loadingProfiles ? (
              <div className="text-muted-foreground flex items-center gap-2 py-2 text-xs">
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                Loading Bin members &amp; profiles...
              </div>
            ) : peopleOptions.length === 0 ? (
              <p className="text-muted-foreground text-xs">
                No Bin members found yet. Add members under People first.
              </p>
            ) : (
              <div className="grid gap-2 sm:grid-cols-2">
                {peopleOptions.map((person) => {
                  const checked = selectedKeys.includes(person.key);
                  return (
                    <label
                      key={person.key}
                      className={cn(
                        "border-border flex cursor-pointer items-center gap-2.5 rounded-lg border px-3 py-2 text-sm transition-colors",
                        checked
                          ? "border-primary/50 bg-primary/8"
                          : "bg-background/60 hover:bg-accent/50",
                      )}
                    >
                      <Checkbox
                        checked={checked}
                        onCheckedChange={() => togglePerson(person.key)}
                      />
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5">
                          {person.is_child ? (
                            <Shield className="text-primary h-3.5 w-3.5 shrink-0" />
                          ) : (
                            <User className="text-muted-foreground h-3.5 w-3.5 shrink-0" />
                          )}
                          <span className="truncate font-medium">{person.display_name}</span>
                          {person.is_child && (
                            <Badge variant="info" className="px-1.5 py-0 text-[0.625rem]">
                              Restricted
                            </Badge>
                          )}
                        </div>
                        {person.shared_account && (
                          <div className="text-muted-foreground truncate text-[0.7rem]">
                            Profile on {person.account_name}&apos;s login
                          </div>
                        )}
                      </div>
                    </label>
                  );
                })}
              </div>
            )}
          </div>

          {/* Step 2: Viewing Hours & Cutoff */}
          <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-3.5">
            <div className="flex items-center gap-2.5">
              <Switch
                id="routine-use-bedtime"
                checked={useBedtime}
                onCheckedChange={setUseBedtime}
              />
              <Label htmlFor="routine-use-bedtime" className="flex cursor-pointer items-center gap-1.5 font-semibold">
                <Moon className="text-primary h-4 w-4" />
                2. Viewing hours &amp; {terms.schedule_closed.toLowerCase()}
              </Label>
            </div>

            {useBedtime && (
              <div className="flex flex-col gap-3 pt-1">
                <div className="flex flex-col gap-1.5">
                  <Label className="text-xs">Weeknights</Label>
                  <div className="flex flex-wrap gap-1.5">
                    {WEEKDAYS.map((wd) => {
                      const active = schoolNights.includes(wd.day);
                      return (
                        <button
                          key={wd.day}
                          type="button"
                          onClick={() => toggleSchoolNight(wd.day)}
                          className={cn(
                            "rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors",
                            active
                              ? "border-primary bg-primary/15 text-foreground"
                              : "border-border bg-background text-muted-foreground hover:text-foreground",
                          )}
                        >
                          {wd.label}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <div className="grid gap-3 sm:grid-cols-3">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="routine-wake" className="text-xs">
                      Opens at
                    </Label>
                    <Input
                      id="routine-wake"
                      type="time"
                      value={wakeTime}
                      onChange={(e) => setWakeTime(e.target.value)}
                    />
                  </div>

                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="routine-school-bed" className="text-xs">
                      Weeknight cutoff
                    </Label>
                    <Input
                      id="routine-school-bed"
                      type="time"
                      value={schoolBedtime}
                      onChange={(e) => setSchoolBedtime(e.target.value)}
                    />
                  </div>

                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="routine-weekend-bed" className="text-xs">
                      Weekend cutoff
                    </Label>
                    <Input
                      id="routine-weekend-bed"
                      type="time"
                      value={differentWeekendBedtime ? weekendBedtime : schoolBedtime}
                      disabled={!differentWeekendBedtime}
                      onChange={(e) => setWeekendBedtime(e.target.value)}
                    />
                  </div>
                </div>

                <div className="flex items-center gap-2.5">
                  <Switch
                    id="routine-diff-weekend-bed"
                    checked={differentWeekendBedtime}
                    onCheckedChange={setDifferentWeekendBedtime}
                  />
                  <Label htmlFor="routine-diff-weekend-bed" className="cursor-pointer text-xs">
                    Use a later cutoff on weekend nights
                  </Label>
                </div>
              </div>
            )}
          </div>

          {/* Step 3: Optional Daily Watch-Time Limit */}
          <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-3.5">
            <div className="flex items-center gap-2.5">
              <Switch
                id="routine-use-allowance"
                checked={useAllowance}
                onCheckedChange={setUseAllowance}
              />
              <Label htmlFor="routine-use-allowance" className="flex cursor-pointer items-center gap-1.5 font-semibold">
                <Clock className="text-primary h-4 w-4" />
                3. Optional daily watch-time limit
              </Label>
            </div>

            {!useAllowance && (
              <p className="text-muted-foreground text-xs">
                Skipping daily limits — only viewing hours will apply.
              </p>
            )}

            {useAllowance && (
              <div className="grid gap-4 pt-1 sm:grid-cols-2">
                <div className="flex flex-col gap-2">
                  <Label htmlFor="routine-daily-mins" className="text-xs">
                    Weekday limit (minutes)
                  </Label>
                  <div className="flex flex-wrap gap-1.5">
                    {ALLOWANCE_PRESETS.map((p) => (
                      <button
                        key={p.minutes}
                        type="button"
                        onClick={() => setDailyLimitMinutes(p.minutes)}
                        className={cn(
                          "rounded-md border px-2 py-0.5 text-xs font-medium",
                          dailyLimitMinutes === p.minutes
                            ? "border-primary bg-primary/15 text-foreground"
                            : "border-border bg-background text-muted-foreground hover:text-foreground",
                        )}
                      >
                        {p.label}
                      </button>
                    ))}
                  </div>
                  <Input
                    id="routine-daily-mins"
                    type="number"
                    min={0}
                    max={1440}
                    value={dailyLimitMinutes}
                    onChange={(e) => setDailyLimitMinutes(Math.max(0, Number(e.target.value) || 0))}
                  />
                </div>

                <div className="flex flex-col gap-2">
                  <Label htmlFor="routine-weekend-mins" className="text-xs">
                    Weekend limit (0 = same as weekday)
                  </Label>
                  <div className="flex flex-wrap gap-1.5">
                    <button
                      type="button"
                      onClick={() => setWeekendLimitMinutes(0)}
                      className={cn(
                        "rounded-md border px-2 py-0.5 text-xs font-medium",
                        weekendLimitMinutes === 0
                          ? "border-primary bg-primary/15 text-foreground"
                          : "border-border bg-background text-muted-foreground hover:text-foreground",
                      )}
                    >
                      Same
                    </button>
                    {ALLOWANCE_PRESETS.map((p) => (
                      <button
                        key={p.minutes}
                        type="button"
                        onClick={() => setWeekendLimitMinutes(p.minutes)}
                        className={cn(
                          "rounded-md border px-2 py-0.5 text-xs font-medium",
                          weekendLimitMinutes === p.minutes
                            ? "border-primary bg-primary/15 text-foreground"
                            : "border-border bg-background text-muted-foreground hover:text-foreground",
                        )}
                      >
                        {p.label}
                      </button>
                    ))}
                  </div>
                  <Input
                    id="routine-weekend-mins"
                    type="number"
                    min={0}
                    max={1440}
                    value={weekendLimitMinutes}
                    onChange={(e) =>
                      setWeekendLimitMinutes(Math.max(0, Number(e.target.value) || 0))
                    }
                  />
                </div>
              </div>
            )}
          </div>

          {/* Live Effective Policy Preview */}
          <div className="border-primary/25 bg-primary/5 flex flex-col gap-3 rounded-xl border p-3.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 text-sm font-semibold">
                <CheckCircle2 className="text-primary h-4 w-4" />
                Live Effective Preview
              </div>
              <div className="flex items-center gap-2">
                <Input
                  type="date"
                  aria-label="Preview date"
                  value={previewDate}
                  onChange={(e) => setPreviewDate(e.target.value)}
                  className="h-7 w-36 text-xs"
                />
                <Input
                  type="time"
                  aria-label="Preview time"
                  value={previewTime}
                  onChange={(e) => setPreviewTime(e.target.value)}
                  className="h-7 w-28 text-xs"
                />
              </div>
            </div>

            {previewLoading ? (
              <div className="text-muted-foreground flex items-center gap-2 text-xs">
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                Checking effective result &amp; conflicts...
              </div>
            ) : previewError ? (
              <p className="text-destructive-label text-xs">{previewError}</p>
            ) : preview ? (
              <div className="flex flex-col gap-2.5">
                <p className="text-foreground text-sm font-medium">{preview.plain_summary}</p>

                {(preview.affected_people ?? []).length > 0 && (
                  <div className="grid gap-2 sm:grid-cols-2">
                    {(preview.affected_people ?? []).map((person) => (
                      <div key={person.target_key} className="flex flex-col gap-1">
                        <span className="text-xs font-medium">{person.display_name}</span>
                        <EffectivePolicyCard policy={person.effective_policy} variant="compact" />
                      </div>
                    ))}
                  </div>
                )}

                {(preview.conflicts ?? []).length > 0 && (
                  <div className="border-warning/35 bg-warning/10 text-warning-label flex flex-col gap-1 rounded-lg border px-3 py-2 text-xs">
                    <div className="flex items-center gap-1.5 font-semibold">
                      <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                      Existing rules that also affect these people
                    </div>
                    {(preview.conflicts ?? []).map((c, idx) => (
                      <p key={`${c.rule_id}-${idx}`} className="leading-snug">
                        • {c.message}
                      </p>
                    ))}
                  </div>
                )}

                {preview.bonus_interaction_note && (
                  <p className="text-muted-foreground flex items-start gap-1.5 text-xs leading-relaxed">
                    <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span>{preview.bonus_interaction_note}</span>
                  </p>
                )}
              </div>
            ) : (
              <p className="text-muted-foreground text-xs">
                Select at least one person above to preview the exact schedule and conflicts.
              </p>
            )}
          </div>

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={saving}
            >
              Cancel
            </Button>
            <Button type="submit" disabled={saving || !buildPayload}>
              {saving ? "Saving..." : editingRoutine ? "Save Changes" : "Save Schedule"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
