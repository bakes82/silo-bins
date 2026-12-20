import {
  Activity,
  BarChart3,
  BellRing,
  BookOpen,
  Boxes,
  Check,
  ChevronDown,
  ChevronUp,
  Clock,
  Coins,
  Eye,
  FolderHeart,
  Gift,
  Home,
  Inbox,
  KeyRound,
  Layers,
  Megaphone,
  RotateCcw,
  Save,
  SlidersHorizontal,
  Sparkles,
  Unlock,
  Users,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { ErrorBanner, LoadingView } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { formatDateTime, formatRelativeTime } from "@/lib/format";
import {
  GENERIC_TERMS,
  resolveTermsLocally,
  SILO_FARM_TERMS,
  useTerms,
} from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  OwnerTerminologyResponse,
  TerminologyBasePreset,
  TerminologyPreset,
  TerminologyTerms,
} from "@/types";

const MAX_TERM_LENGTH = 36;

interface TermFieldMeta {
  key: keyof TerminologyTerms;
  label: string;
  hint: string;
}

interface TermGroupMeta {
  id: string;
  title: string;
  description: string;
  fields: TermFieldMeta[];
}

const TERM_GROUPS: TermGroupMeta[] = [
  {
    id: "groups_roles",
    title: "Groups & Roles",
    description: "Core container names and delegated management titles across the workspace.",
    fields: [
      {
        key: "group_singular",
        label: "Group (Singular)",
        hint: "Top-level delegated container (e.g. Bin, Squad, Group)",
      },
      {
        key: "group_plural",
        label: "Group (Plural)",
        hint: "Plural container label (e.g. Bins, Squads, Groups)",
      },
      {
        key: "subgroup_singular",
        label: "Sub-Group (Singular)",
        hint: "Nested tier inside a group (e.g. Bay, Sub-Bin, Pod)",
      },
      {
        key: "subgroup_plural",
        label: "Sub-Group (Plural)",
        hint: "Plural nested tier label (e.g. Bays, Sub-Bins, Pods)",
      },
      {
        key: "manager_role",
        label: "Primary Manager Role",
        hint: "Delegated group administrator (e.g. Bin Steward, Bin Manager)",
      },
      {
        key: "helper_role",
        label: "Scoped Helper Role",
        hint: "Limited assistant role (e.g. Bin Helper, Co-Manager)",
      },
    ],
  },
  {
    id: "schedules_passes_time",
    title: "Schedules, Passes & Time",
    description: "Viewing hours, exceptions, temporary access unlocks, and time reserve labels.",
    fields: [
      {
        key: "schedules",
        label: "Viewing Schedules",
        hint: "Time controls section title (e.g. Gate Hours, Schedules & Limits)",
      },
      {
        key: "schedule_closed",
        label: "Closed Hours Label",
        hint: "Displayed when viewing hours are closed (e.g. Gate Closed, Quiet Hours)",
      },
      {
        key: "date_exception",
        label: "Date Exception",
        hint: "One-off calendar override (e.g. Open-Gate Exception, Date Exception)",
      },
      {
        key: "pass_singular",
        label: "Temporary Pass (Singular)",
        hint: "Single unlock pass (e.g. Gate Pass, Temporary Pass)",
      },
      {
        key: "pass_plural",
        label: "Temporary Pass (Plural)",
        hint: "Plural passes tab & headings (e.g. Gate Passes, Temporary Passes)",
      },
      {
        key: "group_watch_pass",
        label: "Group Watch Pass",
        hint: "Shared one-time group watch override (e.g. Group Gate Pass, Group Watch Pass)",
      },
      {
        key: "guest_pass",
        label: "Guest Pass",
        hint: "Expiring visitor account label (e.g. Guest Pass, Visitor Pass)",
      },
      {
        key: "time_bank",
        label: "Time Bank",
        hint: "Saved viewing minutes ledger (e.g. Time Reserve, Time Bank)",
      },
      {
        key: "reward",
        label: "Reward",
        hint: "Earned time request & credit label (e.g. Reward, Bonus)",
      },
    ],
  },
  {
    id: "collections_insights_comms",
    title: "Collections, Insights & Comms",
    description: "Curated library shelves, arrivals, analytics, logs, announcements, and queues.",
    fields: [
      {
        key: "collection_singular",
        label: "Shared Collection (Singular)",
        hint: "Single curated shelf (e.g. Crate, Shared Collection, Shelf)",
      },
      {
        key: "collection_plural",
        label: "Shared Collection (Plural)",
        hint: "Plural shelves tab & header (e.g. Crates, Shared Collections)",
      },
      {
        key: "new_arrivals",
        label: "New Arrivals Strip",
        hint: "Member home recent media strip (e.g. Fresh Harvest, New This Week)",
      },
      {
        key: "insights",
        label: "Insights / Analytics",
        hint: "Usage stats & trends surface (e.g. Almanac, Insights)",
      },
      {
        key: "activity_feed",
        label: "Operational Activity Feed",
        hint: "Human-readable change log (e.g. Bin Ledger, Bin Activity)",
      },
      {
        key: "broadcast",
        label: "Broadcasts / Notices",
        hint: "Group announcement tool (e.g. Town Crier, Broadcast)",
      },
      {
        key: "capacity",
        label: "Capacity Pool",
        hint: "Shared stream & transcode ceiling label (e.g. Flow Ceiling, Stream Pool)",
      },
      {
        key: "approval_inbox",
        label: "Approval Inbox",
        hint: "Pending requests & asks queue (e.g. Dispatch Queue, Approval Inbox)",
      },
    ],
  },
];

const SILO_FARM_SAMPLE_PILLS = [
  "Bin / Bay",
  "Gate Hours",
  "Gate Pass",
  "Crates",
  "Fresh Harvest",
  "Almanac",
  "Bin Ledger",
  "Town Crier",
];

const GENERIC_SAMPLE_PILLS = [
  "Bin / Sub-Bin",
  "Schedules & Limits",
  "Temporary Pass",
  "Shared Collections",
  "New This Week",
  "Insights",
  "Bin Activity",
  "Broadcast",
];

function termsToCustomDraft(terms?: Partial<TerminologyTerms> | null): Partial<TerminologyTerms> {
  const out: Partial<TerminologyTerms> = {};
  if (!terms) return out;
  (Object.keys(SILO_FARM_TERMS) as Array<keyof TerminologyTerms>).forEach((k) => {
    const val = terms[k];
    if (typeof val === "string" && val.trim().length > 0) {
      out[k] = val;
    }
  });
  return out;
}

function areDraftsEqual(
  aPreset: TerminologyPreset,
  aBase: TerminologyBasePreset,
  aCustom: Partial<TerminologyTerms>,
  bPreset: TerminologyPreset,
  bBase: TerminologyBasePreset,
  bCustom: Partial<TerminologyTerms>,
): boolean {
  if (aPreset !== bPreset) return false;
  if (aPreset === "custom" && aBase !== bBase) return false;
  if (aPreset !== "custom") return true;
  for (const key of Object.keys(SILO_FARM_TERMS) as Array<keyof TerminologyTerms>) {
    const av = (aCustom[key] ?? "").trim();
    const bv = (bCustom[key] ?? "").trim();
    if (av !== bv) return false;
  }
  return true;
}

export function OwnerTerminologyPanel() {
  const { setResolvedTerminology } = useTerms();

  const [serverData, setServerData] = useState<OwnerTerminologyResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);

  const [preset, setPreset] = useState<TerminologyPreset>("silo_farm");
  const [basePreset, setBasePreset] = useState<TerminologyBasePreset>("silo_farm");
  const [customDraft, setCustomDraft] = useState<Partial<TerminologyTerms>>({});
  const [editorExpanded, setEditorExpanded] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.getOwnerTerminology();
      setServerData(res);
      setPreset(res.config.preset);
      setBasePreset(res.config.base_preset);
      setCustomDraft(termsToCustomDraft(res.config.custom));
      setEditorExpanded(res.config.preset === "custom");
      setResolvedTerminology(res.resolved);
    } catch (err) {
      setError(getErrorMessage(err, "Failed to load terminology settings."));
    } finally {
      setLoading(false);
    }
  }, [setResolvedTerminology]);

  useEffect(() => {
    void load();
  }, [load]);

  const presetDicts = useMemo(
    () => ({
      silo_farm: serverData?.presets?.silo_farm ?? SILO_FARM_TERMS,
      generic: serverData?.presets?.generic ?? GENERIC_TERMS,
    }),
    [serverData?.presets],
  );

  const activeBaseTerms = useMemo(
    () =>
      preset === "generic"
        ? presetDicts.generic
        : preset === "silo_farm"
          ? presetDicts.silo_farm
          : presetDicts[basePreset],
    [preset, basePreset, presetDicts],
  );

  const previewTerms = useMemo(
    () => resolveTermsLocally(preset, basePreset, customDraft),
    [preset, basePreset, customDraft],
  );

  const isDirty = useMemo(() => {
    if (!serverData) return false;
    return !areDraftsEqual(
      preset,
      basePreset,
      customDraft,
      serverData.config.preset,
      serverData.config.base_preset,
      termsToCustomDraft(serverData.config.custom),
    );
  }, [serverData, preset, basePreset, customDraft]);

  const customOverrideCount = useMemo(() => {
    let count = 0;
    const base = presetDicts[basePreset];
    for (const key of Object.keys(SILO_FARM_TERMS) as Array<keyof TerminologyTerms>) {
      const val = (customDraft[key] ?? "").trim();
      if (val.length > 0 && val !== base[key]) {
        count += 1;
      }
    }
    return count;
  }, [customDraft, basePreset, presetDicts]);

  function handleSelectPreset(next: TerminologyPreset) {
    setPreset(next);
    if (next === "silo_farm" || next === "generic") {
      setBasePreset(next);
    } else if (next === "custom") {
      setEditorExpanded(true);
    }
  }

  function handleLoadBaseDefaults(source: TerminologyBasePreset) {
    setPreset("custom");
    setBasePreset(source);
    setCustomDraft({ ...presetDicts[source] });
    setEditorExpanded(true);
    toast.info(
      `Loaded ${source === "silo_farm" ? "Silo Farm" : "Generic"} terms into Custom editor. Save when ready.`,
    );
  }

  function handleFieldChange(key: keyof TerminologyTerms, value: string) {
    const trimmedMax = value.slice(0, MAX_TERM_LENGTH);
    if (preset !== "custom") {
      const nextBase: TerminologyBasePreset = preset === "generic" ? "generic" : "silo_farm";
      setPreset("custom");
      setBasePreset(nextBase);
      setCustomDraft((prev) => ({
        ...prev,
        [key]: trimmedMax,
      }));
      setEditorExpanded(true);
      return;
    }
    setCustomDraft((prev) => ({
      ...prev,
      [key]: trimmedMax,
    }));
  }

  function handleReset() {
    if (!serverData) return;
    setPreset(serverData.config.preset);
    setBasePreset(serverData.config.base_preset);
    setCustomDraft(termsToCustomDraft(serverData.config.custom));
    setEditorExpanded(serverData.config.preset === "custom");
  }

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    setSaving(true);
    try {
      const cleanedCustom: Partial<TerminologyTerms> = {};
      if (preset === "custom") {
        for (const key of Object.keys(SILO_FARM_TERMS) as Array<keyof TerminologyTerms>) {
          const val = (customDraft[key] ?? "").trim();
          if (val.length > 0) {
            cleanedCustom[key] = val;
          }
        }
      }

      const res = await api.updateOwnerTerminology({
        preset,
        base_preset: preset === "custom" ? basePreset : preset,
        custom: preset === "custom" ? cleanedCustom : undefined,
      });

      setServerData(res);
      setPreset(res.config.preset);
      setBasePreset(res.config.base_preset);
      setCustomDraft(termsToCustomDraft(res.config.custom));
      setResolvedTerminology(res.resolved);

      const presetName =
        res.config.preset === "silo_farm"
          ? "Silo Farm"
          : res.config.preset === "generic"
            ? "Generic"
            : "Custom";
      toast.success(`Terminology updated to ${presetName} across the server.`);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save terminology settings."));
    } finally {
      setSaving(false);
    }
  }

  if (loading && !serverData) {
    return <LoadingView label="Loading terminology settings..." />;
  }

  return (
    <form onSubmit={(e) => void handleSave(e)} className="flex flex-col gap-6">
      {error && <ErrorBanner message={error} onRetry={() => void load()} />}

      {/* Header & Preset Selector Card */}
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
          <div className="space-y-1">
            <CardTitle className="flex flex-wrap items-center gap-2">
              <BookOpen className="text-primary h-4 w-4" />
              Server-Wide Vocabulary
              {isDirty && (
                <Badge variant="warning" className="text-[0.68rem]">
                  Unsaved changes
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              Choose the vocabulary used everywhere across your server — navigation, dashboards,
              member status cards, request flows, and notifications. Changes apply live for every
              member and manager.
            </CardDescription>
            {serverData?.config.updated_at && (
              <p
                className="text-muted-foreground pt-0.5 text-xs"
                title={formatDateTime(serverData.config.updated_at)}
              >
                Last updated {formatRelativeTime(serverData.config.updated_at)}
                {serverData.config.updated_by ? ` by ${serverData.config.updated_by}` : ""}
              </p>
            )}
          </div>

          <div className="flex shrink-0 flex-wrap items-center gap-2">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={!isDirty || saving}
              onClick={handleReset}
            >
              <RotateCcw className="h-3.5 w-3.5" />
              Reset
            </Button>
            <Button type="submit" size="sm" disabled={saving || !isDirty}>
              <Save className="h-3.5 w-3.5" />
              {saving ? "Saving..." : "Save Terminology"}
            </Button>
          </div>
        </CardHeader>

        <CardContent className="space-y-5">
          {/* 3 Selectable Mode Cards */}
          <div className="grid gap-3.5 lg:grid-cols-3" role="radiogroup" aria-label="Vocabulary preset">
            {/* Silo Farm (Default) */}
            <button
              type="button"
              role="radio"
              aria-checked={preset === "silo_farm"}
              onClick={() => handleSelectPreset("silo_farm")}
              className={cn(
                "flex flex-col justify-between gap-3 rounded-2xl border p-4 text-start transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring",
                preset === "silo_farm"
                  ? "border-primary bg-primary/[0.06] ring-1 ring-primary/30 shadow-xs"
                  : "border-border bg-surface/40 hover:bg-surface/80",
              )}
            >
              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Sparkles className="text-primary h-4 w-4 shrink-0" />
                    <span className="text-sm font-semibold">Silo Farm</span>
                    <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                      Default
                    </Badge>
                  </div>
                  <div
                    className={cn(
                      "flex h-5 w-5 shrink-0 items-center justify-center rounded-full border transition-colors",
                      preset === "silo_farm"
                        ? "border-primary bg-primary text-primary-foreground"
                        : "border-border bg-background",
                    )}
                  >
                    {preset === "silo_farm" && <Check className="h-3 w-3" />}
                  </div>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Distinctive Silo-native flavor with warm, memorable terms for every surface.
                </p>
              </div>
              <div className="flex flex-wrap gap-1.5 pt-1">
                {SILO_FARM_SAMPLE_PILLS.map((pill) => (
                  <Badge
                    key={pill}
                    variant={preset === "silo_farm" ? "default" : "outline"}
                    className="px-2 py-0 text-[0.65rem] font-medium"
                  >
                    {pill}
                  </Badge>
                ))}
              </div>
            </button>

            {/* Generic */}
            <button
              type="button"
              role="radio"
              aria-checked={preset === "generic"}
              onClick={() => handleSelectPreset("generic")}
              className={cn(
                "flex flex-col justify-between gap-3 rounded-2xl border p-4 text-start transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring",
                preset === "generic"
                  ? "border-primary bg-primary/[0.06] ring-1 ring-primary/30 shadow-xs"
                  : "border-border bg-surface/40 hover:bg-surface/80",
              )}
            >
              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Layers className="text-primary h-4 w-4 shrink-0" />
                    <span className="text-sm font-semibold">Generic</span>
                    <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                      Neutral
                    </Badge>
                  </div>
                  <div
                    className={cn(
                      "flex h-5 w-5 shrink-0 items-center justify-center rounded-full border transition-colors",
                      preset === "generic"
                        ? "border-primary bg-primary text-primary-foreground"
                        : "border-border bg-background",
                    )}
                  >
                    {preset === "generic" && <Check className="h-3 w-3" />}
                  </div>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Clean, literal labels that stay universally familiar for any group or audience.
                </p>
              </div>
              <div className="flex flex-wrap gap-1.5 pt-1">
                {GENERIC_SAMPLE_PILLS.map((pill) => (
                  <Badge
                    key={pill}
                    variant={preset === "generic" ? "default" : "outline"}
                    className="px-2 py-0 text-[0.65rem] font-medium"
                  >
                    {pill}
                  </Badge>
                ))}
              </div>
            </button>

            {/* Custom */}
            <button
              type="button"
              role="radio"
              aria-checked={preset === "custom"}
              onClick={() => handleSelectPreset("custom")}
              className={cn(
                "flex flex-col justify-between gap-3 rounded-2xl border p-4 text-start transition-all outline-none focus-visible:ring-2 focus-visible:ring-ring",
                preset === "custom"
                  ? "border-primary bg-primary/[0.06] ring-1 ring-primary/30 shadow-xs"
                  : "border-border bg-surface/40 hover:bg-surface/80",
              )}
            >
              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <SlidersHorizontal className="text-primary h-4 w-4 shrink-0" />
                    <span className="text-sm font-semibold">Custom</span>
                    {preset === "custom" && customOverrideCount > 0 && (
                      <Badge variant="info" className="px-1.5 py-0 text-[0.65rem] tabular-nums">
                        {customOverrideCount} customized
                      </Badge>
                    )}
                  </div>
                  <div
                    className={cn(
                      "flex h-5 w-5 shrink-0 items-center justify-center rounded-full border transition-colors",
                      preset === "custom"
                        ? "border-primary bg-primary text-primary-foreground"
                        : "border-border bg-background",
                    )}
                  >
                    {preset === "custom" && <Check className="h-3 w-3" />}
                  </div>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Craft your own server vocabulary. Start from either preset and rename any of the
                  23 variable terms; blank fields inherit your chosen fallback preset.
                </p>
              </div>
              <div className="flex flex-wrap gap-1.5 pt-1">
                <Badge variant="secondary" className="px-2 py-0 text-[0.65rem]">
                  Base: {basePreset === "silo_farm" ? "Silo Farm" : "Generic"}
                </Badge>
                <Badge variant="outline" className="px-2 py-0 text-[0.65rem]">
                  23 editable variables
                </Badge>
              </div>
            </button>
          </div>
        </CardContent>
      </Card>

      {/* Live Preview Card */}
      <Card className="border-primary/25 bg-primary/[0.02]">
        <CardHeader className="pb-3">
          <CardTitle className="flex items-center gap-2 text-base">
            <Eye className="text-primary h-4 w-4" />
            Live Preview
            <Badge variant="secondary" className="text-[0.68rem]">
              {preset === "silo_farm"
                ? "Silo Farm"
                : preset === "generic"
                  ? "Generic"
                  : "Custom"}
            </Badge>
          </CardTitle>
          <CardDescription>
            Updates in real time as you switch presets or edit terms — previewing manager
            navigation, member status banners, and dashboard actions.
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4 lg:grid-cols-3">
          {/* Preview 1: Sidebar & Sub-tabs */}
          <div className="border-border bg-card space-y-3 rounded-xl border p-3.5">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 text-xs font-semibold">
                <Boxes className="text-primary h-3.5 w-3.5" />
                <span>My {previewTerms.group_singular} · {previewTerms.group_plural}</span>
              </div>
              <Badge variant="outline" className="px-1.5 py-0 text-[0.62rem]">
                {previewTerms.manager_role}
              </Badge>
            </div>
            <div className="flex flex-wrap gap-1">
              {[
                { icon: Home, label: "Home" },
                { icon: Inbox, label: "Requests" },
                { icon: Users, label: "Members" },
                { icon: SlidersHorizontal, label: "Settings" },
              ].map((nav) => {
                const Icon = nav.icon;
                return (
                  <span
                    key={nav.label}
                    className="bg-surface text-foreground border-border/70 inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[0.68rem] font-medium"
                  >
                    <Icon className="h-2.5 w-2.5 text-muted-foreground" />
                    {nav.label}
                  </span>
                );
              })}
            </div>
            <div className="space-y-1.5 pt-0.5 text-[0.68rem]">
              <div className="text-muted-foreground font-medium">Members sub-tabs</div>
              <div className="flex flex-wrap gap-1">
                <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                  People &amp; {previewTerms.subgroup_plural}
                </Badge>
                <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                  {previewTerms.schedules}
                </Badge>
                <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                  {previewTerms.pass_plural}
                </Badge>
              </div>
              <div className="text-muted-foreground pt-1 font-medium">Settings sub-tabs</div>
              <div className="flex flex-wrap gap-1">
                <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                  {previewTerms.collection_plural}
                </Badge>
                <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                  {previewTerms.insights}
                </Badge>
                <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                  {previewTerms.broadcast} &amp; Webhooks
                </Badge>
              </div>
            </div>
          </div>

          {/* Preview 2: Member Status Banner */}
          <div className="border-border bg-card flex flex-col justify-between gap-3 rounded-xl border p-3.5">
            <div className="space-y-2">
              <div className="text-muted-foreground text-[0.68rem] font-medium uppercase tracking-wider">
                Member Status Banner
              </div>
              <div className="border-warning/35 bg-warning/10 rounded-lg border p-2.5">
                <div className="flex items-center gap-1.5 text-xs font-semibold">
                  <Clock className="text-warning-label h-3.5 w-3.5 shrink-0" />
                  <span>{previewTerms.schedule_closed} until 7:00 AM</span>
                </div>
                <p className="text-muted-foreground mt-0.5 text-[0.68rem]">
                  Controlled by {previewTerms.schedules} · Override with a{" "}
                  {previewTerms.date_exception}
                </p>
              </div>
            </div>
            <div className="flex flex-wrap gap-1.5">
              <span className="border-border bg-surface inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-[0.68rem] font-medium">
                <Unlock className="text-primary h-3 w-3" />
                Ask for {previewTerms.pass_singular}
              </span>
              <span className="border-border bg-surface inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-[0.68rem] font-medium">
                <Gift className="text-primary h-3 w-3" />
                Request {previewTerms.reward}
              </span>
              <span className="border-border bg-surface inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-[0.68rem] font-medium">
                <Coins className="text-primary h-3 w-3" />
                {previewTerms.time_bank}
              </span>
            </div>
          </div>

          {/* Preview 3: Dashboard & Arrivals */}
          <div className="border-border bg-card flex flex-col justify-between gap-3 rounded-xl border p-3.5">
            <div className="space-y-2">
              <div className="text-muted-foreground text-[0.68rem] font-medium uppercase tracking-wider">
                Dashboard &amp; Member Home
              </div>
              <div className="flex flex-wrap gap-1.5">
                <span className="border-primary/30 bg-primary/10 text-foreground inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-[0.68rem] font-semibold">
                  <Sparkles className="text-primary h-3 w-3" />
                  {previewTerms.new_arrivals}
                </span>
                <span className="border-border bg-surface inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-[0.68rem] font-medium">
                  <KeyRound className="text-primary h-3 w-3" />
                  {previewTerms.group_watch_pass}
                </span>
                <span className="border-border bg-surface inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-[0.68rem] font-medium">
                  <Megaphone className="text-primary h-3 w-3" />
                  {previewTerms.broadcast}
                </span>
              </div>
            </div>
            <div className="border-border/70 grid grid-cols-2 gap-1.5 border-t pt-2.5 text-[0.68rem]">
              <div className="text-muted-foreground flex items-center gap-1 truncate">
                <BellRing className="h-3 w-3 shrink-0" />
                <span className="truncate">{previewTerms.approval_inbox}</span>
              </div>
              <div className="text-muted-foreground flex items-center gap-1 truncate">
                <Activity className="h-3 w-3 shrink-0" />
                <span className="truncate">{previewTerms.activity_feed}</span>
              </div>
              <div className="text-muted-foreground flex items-center gap-1 truncate">
                <BarChart3 className="h-3 w-3 shrink-0" />
                <span className="truncate">{previewTerms.capacity}</span>
              </div>
              <div className="text-muted-foreground flex items-center gap-1 truncate">
                <FolderHeart className="h-3 w-3 shrink-0" />
                <span className="truncate">{previewTerms.collection_singular}</span>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

      {/* Variable Term Inputs (always visible in Custom; expandable with one click in Preset mode) */}
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex items-center gap-2 text-base">
              <SlidersHorizontal className="text-primary h-4 w-4" />
              {preset === "custom"
                ? "Custom Variable Terms"
                : `${preset === "silo_farm" ? "Silo Farm" : "Generic"} Variable Terms`}
            </CardTitle>
            <CardDescription>
              {preset === "custom"
                ? `Edit any term below (up to ${MAX_TERM_LENGTH} characters). Blank fields automatically fall back to ${basePreset === "silo_farm" ? "Silo Farm" : "Generic"} defaults.`
                : "Inspect every variable term in this preset, or edit any field to switch to Custom mode."}
            </CardDescription>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {preset === "custom" ? (
              <>
                <Button
                  type="button"
                  size="xs"
                  variant={basePreset === "silo_farm" ? "secondary" : "outline"}
                  onClick={() => handleLoadBaseDefaults("silo_farm")}
                >
                  Load Silo Farm defaults
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant={basePreset === "generic" ? "secondary" : "outline"}
                  onClick={() => handleLoadBaseDefaults("generic")}
                >
                  Load Generic defaults
                </Button>
              </>
            ) : (
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => setEditorExpanded((prev) => !prev)}
              >
                {editorExpanded ? (
                  <>
                    <ChevronUp className="h-3.5 w-3.5" />
                    Hide term table
                  </>
                ) : (
                  <>
                    <ChevronDown className="h-3.5 w-3.5" />
                    View or customize all 23 terms
                  </>
                )}
              </Button>
            )}
          </div>
        </CardHeader>

        {(preset === "custom" || editorExpanded) && (
          <CardContent className="space-y-6">
            {preset === "custom" && (
              <div className="border-border bg-surface/40 flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3.5 py-2.5 text-xs">
                <span className="text-muted-foreground">
                  Fallback preset for blank fields:
                </span>
                <div className="flex items-center gap-1.5">
                  <Button
                    type="button"
                    size="xs"
                    variant={basePreset === "silo_farm" ? "default" : "outline"}
                    onClick={() => setBasePreset("silo_farm")}
                  >
                    Silo Farm
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant={basePreset === "generic" ? "default" : "outline"}
                    onClick={() => setBasePreset("generic")}
                  >
                    Generic
                  </Button>
                </div>
              </div>
            )}

            {TERM_GROUPS.map((group) => (
              <div key={group.id} className="space-y-3">
                <div className="border-border/70 border-b pb-2">
                  <h3 className="text-sm font-semibold">{group.title}</h3>
                  <p className="text-muted-foreground text-xs">{group.description}</p>
                </div>

                <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                  {group.fields.map((field) => {
                    const fallbackVal = activeBaseTerms[field.key];
                    const currentVal =
                      preset === "custom"
                        ? (customDraft[field.key] ?? "")
                        : activeBaseTerms[field.key];
                    const isOverridden =
                      preset === "custom" &&
                      currentVal.trim().length > 0 &&
                      currentVal.trim() !== fallbackVal;

                    return (
                      <div key={field.key} className="flex flex-col gap-1.5">
                        <div className="flex items-center justify-between gap-2">
                          <Label
                            htmlFor={`term-${field.key}`}
                            className="flex items-center gap-1.5 text-xs font-medium"
                          >
                            <span>{field.label}</span>
                            {isOverridden && (
                              <Badge variant="info" className="px-1 py-0 text-[0.6rem]">
                                Custom
                              </Badge>
                            )}
                          </Label>
                          <span className="text-muted-foreground text-[0.65rem] tabular-nums">
                            {currentVal.length}/{MAX_TERM_LENGTH}
                          </span>
                        </div>
                        <Input
                          id={`term-${field.key}`}
                          value={currentVal}
                          placeholder={fallbackVal}
                          maxLength={MAX_TERM_LENGTH}
                          onChange={(e) => handleFieldChange(field.key, e.target.value)}
                        />
                        <p className="text-muted-foreground text-[0.68rem] leading-snug">
                          {field.hint}
                        </p>
                      </div>
                    );
                  })}
                </div>
              </div>
            ))}

            {/* Bottom Sticky-feeling Save Bar */}
            <div className="border-border/70 flex flex-wrap items-center justify-between gap-3 border-t pt-4">
              <p className="text-muted-foreground text-xs">
                {isDirty
                  ? "Save to push your updated vocabulary live to all connected users."
                  : "All terminology changes are saved and active."}
              </p>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={!isDirty || saving}
                  onClick={handleReset}
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  Reset
                </Button>
                <Button type="submit" size="sm" disabled={saving || !isDirty}>
                  <Save className="h-3.5 w-3.5" />
                  {saving ? "Saving..." : "Save Terminology"}
                </Button>
              </div>
            </div>
          </CardContent>
        )}
      </Card>
    </form>
  );
}
