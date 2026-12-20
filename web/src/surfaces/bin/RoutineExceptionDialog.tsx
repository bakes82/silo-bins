import { CalendarClock, CalendarDays, Info, Loader2 } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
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
import type { BinMemberProfileOption } from "@/types";

const COMMON_TIMEZONES = [
  "America/New_York",
  "America/Chicago",
  "America/Denver",
  "America/Los_Angeles",
  "America/Phoenix",
  "America/Anchorage",
  "Pacific/Honolulu",
  "Europe/London",
  "Europe/Paris",
  "Europe/Berlin",
  "Australia/Sydney",
  "UTC",
] as const;

function todayISO(): string {
  const now = new Date();
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, "0");
  const d = String(now.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

function addDaysISO(dateStr: string, days: number): string {
  const parts = dateStr.split("-").map((n) => Number.parseInt(n, 10));
  if (parts.length !== 3 || parts.some((n) => Number.isNaN(n))) return "";
  const dt = new Date(Date.UTC(parts[0], parts[1] - 1, parts[2] + days));
  return dt.toISOString().slice(0, 10);
}

interface RoutineExceptionDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  defaultTimezone?: string;
  onSaved: () => Promise<void> | void;
}

export function RoutineExceptionDialog({
  open,
  onOpenChange,
  binId,
  defaultTimezone,
  onSaved,
}: RoutineExceptionDialogProps) {
  const { terms } = useTerms();
  const [profiles, setProfiles] = useState<BinMemberProfileOption[]>([]);
  const [loadingProfiles, setLoadingProfiles] = useState(false);

  const [name, setName] = useState("");
  const [startDate, setStartDate] = useState(todayISO());
  const [endDate, setEndDate] = useState(todayISO());
  const [timezone, setTimezone] = useState(defaultTimezone || "UTC");
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [useWeekendRoutine, setUseWeekendRoutine] = useState(true);
  const [overrideSchedule, setOverrideSchedule] = useState(false);
  const [wakeTime, setWakeTime] = useState("07:00");
  const [bedtime, setBedtime] = useState("22:00");
  const [overrideBudget, setOverrideBudget] = useState(false);
  const [dailyLimitMinutes, setDailyLimitMinutes] = useState("120");
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open) return;
    const today = todayISO();
    setName("");
    setStartDate(today);
    setEndDate(today);
    setTimezone(defaultTimezone || Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");
    setUseWeekendRoutine(true);
    setOverrideSchedule(false);
    setWakeTime("07:00");
    setBedtime("22:00");
    setOverrideBudget(false);
    setDailyLimitMinutes("120");

    let active = true;
    setLoadingProfiles(true);
    api
      .listBinMemberProfiles(binId)
      .then((items) => {
        if (!active) return;
        setProfiles(items);
        const childKeys = items.filter((p) => p.is_child).map((p) => p.key);
        setSelectedKeys(childKeys);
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
  }, [open, binId, defaultTimezone]);

  const timezoneOptions = useMemo(() => {
    const set = new Set<string>(COMMON_TIMEZONES);
    if (timezone) set.add(timezone);
    return Array.from(set);
  }, [timezone]);

  const returnToNormalDate = useMemo(() => addDaysISO(endDate, 1), [endDate]);

  function toggleProfile(key: string, checked: boolean) {
    setSelectedKeys((prev) => {
      if (checked) return prev.includes(key) ? prev : [...prev, key];
      return prev.filter((k) => k !== key);
    });
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const trimmedName = name.trim();
    if (!trimmedName) {
      toast.error("Give this exception a short name (e.g. Holiday Break or Travel Week).");
      return;
    }
    if (!startDate || !endDate || endDate < startDate) {
      toast.error("Choose a valid start date and finite end date.");
      return;
    }
    if (selectedKeys.length === 0) {
      toast.error("Select at least one member or profile.");
      return;
    }
    if (!useWeekendRoutine && !overrideSchedule && !overrideBudget) {
      toast.error("Enable at least one schedule adjustment for these dates.");
      return;
    }

    const targets = selectedKeys
      .map((key) => profiles.find((p) => p.key === key))
      .filter((p): p is BinMemberProfileOption => Boolean(p))
      .map((p) => ({ user_id: p.user_id, profile_id: p.profile_id || undefined }));

    const parsedLimit = Number.parseInt(dailyLimitMinutes, 10);
    setSaving(true);
    try {
      await api.createRoutineException(binId, {
        name: trimmedName,
        targets,
        timezone,
        start_date: startDate,
        end_date: endDate,
        use_weekend_routine: useWeekendRoutine,
        override_schedule: overrideSchedule,
        wake_time: overrideSchedule ? wakeTime : undefined,
        bedtime: overrideSchedule ? bedtime : undefined,
        override_budget: overrideBudget,
        daily_limit_minutes: overrideBudget ? Math.max(0, Number.isFinite(parsedLimit) ? parsedLimit : 0) : 0,
      });
      toast.success(
        `Scheduled "${trimmedName}" (${startDate} – ${endDate}). Regular schedules return automatically on ${returnToNormalDate}.`,
      );
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to schedule ${terms.date_exception.toLowerCase()}.`));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <CalendarClock className="text-primary h-5 w-5" />
            {terms.date_exception}
          </DialogTitle>
          <DialogDescription>
            Temporarily adjust {terms.schedules.toLowerCase()} or daily limits for specific dates (holidays, travel,
            or events) — automatically ends on the return date.
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="rexc-name">Exception name</Label>
            <Input
              id="rexc-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="e.g. Holiday Break, Travel Week, Special Event"
              maxLength={80}
              required
            />
          </div>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="rexc-start">Start date (inclusive)</Label>
              <Input
                id="rexc-start"
                type="date"
                value={startDate}
                onChange={(e) => {
                  const next = e.target.value;
                  setStartDate(next);
                  if (endDate < next) setEndDate(next);
                }}
                required
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="rexc-end">End date (inclusive, max 60 days)</Label>
              <Input
                id="rexc-end"
                type="date"
                min={startDate}
                value={endDate}
                onChange={(e) => setEndDate(e.target.value)}
                required
              />
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="rexc-tz">Timezone</Label>
            <Select value={timezone} onValueChange={setTimezone}>
              <SelectTrigger id="rexc-tz">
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

          {/* Target people / profiles */}
          <div className="flex flex-col gap-2">
            <Label>Who does this apply to?</Label>
            <div className="border-border bg-surface/50 max-h-40 space-y-2 overflow-y-auto rounded-xl border p-3">
              {loadingProfiles ? (
                <div className="text-muted-foreground flex items-center gap-2 text-xs">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  Loading Bin profiles...
                </div>
              ) : profiles.length === 0 ? (
                <p className="text-muted-foreground text-xs">No profiles available.</p>
              ) : (
                profiles.map((p) => {
                  const checked = selectedKeys.includes(p.key);
                  return (
                    <div key={p.key} className="flex items-center gap-2.5">
                      <Checkbox
                        id={`rexc-target-${p.key}`}
                        checked={checked}
                        onCheckedChange={(v) => toggleProfile(p.key, v === true)}
                      />
                      <Label
                        htmlFor={`rexc-target-${p.key}`}
                        className="flex cursor-pointer flex-wrap items-center gap-1.5 text-sm font-normal"
                      >
                        <span className="font-medium">{p.profile_name}</span>
                        <span className="text-muted-foreground text-xs">({p.username})</span>
                        {p.is_child && (
                          <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                            Restricted
                          </Badge>
                        )}
                      </Label>
                    </div>
                  );
                })
              )}
            </div>
          </div>

          {/* Left-aligned switches for schedule & budget overrides */}
          <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-3.5">
            <div className="flex items-center gap-2.5">
              <Switch
                id="rexc-weekend"
                checked={useWeekendRoutine}
                onCheckedChange={setUseWeekendRoutine}
              />
              <Label htmlFor="rexc-weekend" className="cursor-pointer text-sm">
                Use weekend schedule on these dates
              </Label>
            </div>

            <div className="flex flex-col gap-2">
              <div className="flex items-center gap-2.5">
                <Switch
                  id="rexc-sched"
                  checked={overrideSchedule}
                  onCheckedChange={setOverrideSchedule}
                />
                <Label htmlFor="rexc-sched" className="cursor-pointer text-sm">
                  Set custom viewing hours &amp; cutoff
                </Label>
              </div>
              {overrideSchedule && (
                <div className="grid grid-cols-2 gap-3 ps-8">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="rexc-wake" className="text-xs">
                      Opens at
                    </Label>
                    <Input
                      id="rexc-wake"
                      type="time"
                      value={wakeTime}
                      onChange={(e) => setWakeTime(e.target.value)}
                    />
                  </div>
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="rexc-bed" className="text-xs">
                      Cutoff
                    </Label>
                    <Input
                      id="rexc-bed"
                      type="time"
                      value={bedtime}
                      onChange={(e) => setBedtime(e.target.value)}
                    />
                  </div>
                </div>
              )}
            </div>

            <div className="flex flex-col gap-2">
              <div className="flex items-center gap-2.5">
                <Switch
                  id="rexc-budget"
                  checked={overrideBudget}
                  onCheckedChange={setOverrideBudget}
                />
                <Label htmlFor="rexc-budget" className="cursor-pointer text-sm">
                  Set custom daily watch limit
                </Label>
              </div>
              {overrideBudget && (
                <div className="flex flex-col gap-1.5 ps-8">
                  <Label htmlFor="rexc-limit" className="text-xs">
                    Daily limit in minutes (0 = no daily cap)
                  </Label>
                  <Input
                    id="rexc-limit"
                    type="number"
                    min={0}
                    max={1440}
                    value={dailyLimitMinutes}
                    onChange={(e) => setDailyLimitMinutes(e.target.value)}
                  />
                </div>
              )}
            </div>
          </div>

          {returnToNormalDate && (
            <div className="border-info/30 bg-info/8 text-info-label flex items-start gap-2 rounded-xl border px-3 py-2 text-xs">
              <Info className="mt-0.5 h-4 w-4 shrink-0" />
              <span>
                Your regular schedules stay untouched underneath and return automatically on{" "}
                <strong>{returnToNormalDate}</strong>.
              </span>
            </div>
          )}

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={saving}
            >
              Cancel
            </Button>
            <Button type="submit" disabled={saving}>
              {saving ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <CalendarDays className="h-4 w-4" />
              )}
              {saving ? "Scheduling..." : "Schedule Exception"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
