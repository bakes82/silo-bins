import {
  AlertTriangle,
  Check,
  Clock,
  Download,
  Film,
  Info,
  Library,
  Loader2,
  Search,
  ShieldCheck,
  SlidersHorizontal,
  Timer,
  Tv,
  Unlock,
  X,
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
import { WizardFooter, WizardStepper, type WizardStepDef } from "@/components/ui/wizard";
import { formatLimit, formatQuality, safeHttpUrl } from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  BinLibrary,
  BinMemberView,
  BinOverview,
  CatalogItem,
  TimedPassCreateInput,
  TimedPassOverrideSpec,
  TimedPassPreview,
  UserProfile,
} from "@/types";

interface TimedPassDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  overview: BinOverview;
  initialMember?: BinMemberView | null;
  onCreated: () => Promise<void> | void;
}

const TIMED_PASS_STEPS: ReadonlyArray<WizardStepDef> = [
  {
    id: "type-member",
    title: "Pass Type & Member",
    subtitle: "Pick what kind of temporary access to grant and who receives it.",
  },
  {
    id: "what-to-unlock",
    title: "What to Unlock",
    subtitle: "Choose the title or temporary policy upgrades for this pass.",
  },
  {
    id: "duration-confirm",
    title: "Duration & Confirm",
    subtitle: "Set when this pass expires and automatically reverts.",
  },
];

const DURATION_PRESETS: ReadonlyArray<{ hours: number; label: string }> = [
  { hours: 2, label: "2h" },
  { hours: 4, label: "4h" },
  { hours: 12, label: "12h" },
  { hours: 24, label: "24h" },
  { hours: 48, label: "48h" },
  { hours: 168, label: "7d" },
];

const QUALITY_RANK: Record<string, number> = {
  "480p": 1,
  "720p": 2,
  "1080p": 3,
  "1440p": 4,
  "4k": 5,
  "2160p": 5,
  original: 6,
};

const ALL_QUALITY_OPTIONS: ReadonlyArray<{ value: string; label: string; rank: number }> = [
  { value: "4k", label: "4K (2160p)", rank: 5 },
  { value: "1440p", label: "1440p", rank: 4 },
  { value: "1080p", label: "1080p", rank: 3 },
  { value: "720p", label: "720p", rank: 2 },
  { value: "480p", label: "480p", rank: 1 },
];

function parentQualityRank(raw: string | null | undefined): number {
  if (!raw || !raw.trim()) return 6;
  return QUALITY_RANK[raw.trim().toLowerCase()] ?? 6;
}

function parseOptionalInt(raw: string): number | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  const n = Number.parseInt(trimmed, 10);
  return Number.isNaN(n) ? null : Math.max(0, n);
}

function formatDurationHuman(hours: number, minutes: number): string {
  const parts: string[] = [];
  if (hours >= 24 && hours % 24 === 0 && minutes === 0) {
    const days = hours / 24;
    return `${days}d (${hours}h)`;
  }
  if (hours > 0) parts.push(`${hours}h`);
  if (minutes > 0) parts.push(`${minutes}m`);
  return parts.length > 0 ? parts.join(" ") : "0m";
}

function formatExpirationTimestamp(nowMs: number, totalHours: number): string {
  const expiresAt = new Date(nowMs + totalHours * 3600 * 1000);
  return expiresAt.toLocaleString(undefined, {
    weekday: "short",
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
}

export function TimedPassDialog({
  open,
  onOpenChange,
  overview,
  initialMember,
  onCreated,
}: TimedPassDialogProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canTitleUnlock = hasCap("catalog_read") && hasCap("profiles");
  const { bin, parent_group: parent } = overview;
  const subGroups = overview.sub_groups ?? [];
  const allGroups = useMemo(() => [parent, ...subGroups], [parent, subGroups]);
  const eligibleMembers = useMemo(
    () => (overview.members ?? []).filter((m) => m.role !== "admin" && !m.is_owner),
    [overview.members],
  );

  const prevOpenRef = useRef(false);
  const bodyRef = useRef<HTMLDivElement | null>(null);

  const [currentStep, setCurrentStep] = useState(0);
  const [maxReachedStep, setMaxReachedStep] = useState(0);

  const [intent, setIntent] = useState<
    "title_tonight" | "trip_downloads" | "stream_boost" | "advanced_policy"
  >("title_tonight");
  const [kind, setKind] = useState<"title_unlock" | "policy_boost">("title_unlock");
  const [previewData, setPreviewData] = useState<TimedPassPreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [selectedMemberId, setSelectedMemberId] = useState("");
  const [customHours, setCustomHours] = useState("24");
  const [customMinutes, setCustomMinutes] = useState("0");
  const [label, setLabel] = useState("");
  const [reason, setReason] = useState("");

  // Policy Boost fields
  const [binLibraries, setBinLibraries] = useState<BinLibrary[]>([]);
  const [librariesLoading, setLibrariesLoading] = useState(false);
  const [addLibraryIds, setAddLibraryIds] = useState<string[]>([]);
  const [boostTranscode, setBoostTranscode] = useState(false);
  const [boostDownload, setBoostDownload] = useState(false);
  const [boostRequests, setBoostRequests] = useState(false);
  const [boostMaxStreams, setBoostMaxStreams] = useState("");
  const [boostMaxTranscodes, setBoostMaxTranscodes] = useState("");
  const [boostPriority, setBoostPriority] = useState("");
  const [boostQuality, setBoostQuality] = useState("__unchanged__");
  const [boostGroupId, setBoostGroupId] = useState("__unchanged__");

  // Title Unlock fields
  const [profiles, setProfiles] = useState<UserProfile[]>([]);
  const [profilesLoading, setProfilesLoading] = useState(false);
  const [selectedProfileId, setSelectedProfileId] = useState("");
  const [catalogQuery, setCatalogQuery] = useState("");
  const [catalogResults, setCatalogResults] = useState<CatalogItem[]>([]);
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [selectedTitle, setSelectedTitle] = useState<CatalogItem | null>(null);
  const [failedPosterIds, setFailedPosterIds] = useState<Record<string, boolean>>({});

  const [nowMs, setNowMs] = useState(() => Date.now());
  const [saving, setSaving] = useState(false);

  const selectedMember = useMemo(
    () => eligibleMembers.find((m) => m.id === selectedMemberId) ?? null,
    [eligibleMembers, selectedMemberId],
  );

  const selectedProfile = useMemo(
    () => profiles.find((p) => p.id === selectedProfileId) ?? null,
    [profiles, selectedProfileId],
  );

  const allowedQualityOptions = useMemo(() => {
    const cap = parentQualityRank(parent.max_playback_quality);
    return ALL_QUALITY_OPTIONS.filter((opt) => opt.rank <= cap);
  }, [parent.max_playback_quality]);

  // Reset form strictly when dialog transitions closed -> open.
  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    prevOpenRef.current = open;
    if (!open || wasOpen) return;

    const defaultMember =
      (initialMember && eligibleMembers.find((m) => m.id === initialMember.id)) ||
      eligibleMembers[0] ||
      null;

    setCurrentStep(0);
    setMaxReachedStep(0);
    if (canTitleUnlock) {
      setIntent("title_tonight");
      setKind("title_unlock");
      setCustomHours("4");
    } else {
      setIntent("stream_boost");
      setKind("policy_boost");
      setCustomHours("24");
    }
    setPreviewData(null);
    setSelectedMemberId(defaultMember?.id ?? "");
    setCustomMinutes("0");
    setLabel("");
    setReason("");
    setAddLibraryIds([]);
    setBoostTranscode(false);
    setBoostDownload(false);
    setBoostRequests(false);
    setBoostMaxStreams("");
    setBoostMaxTranscodes("");
    setBoostPriority("");
    setBoostQuality("__unchanged__");
    setBoostGroupId("__unchanged__");
    setSelectedProfileId("");
    setCatalogQuery("");
    setCatalogResults([]);
    setSelectedTitle(null);
    setFailedPosterIds({});
    setNowMs(Date.now());
  }, [open, initialMember, eligibleMembers]);

  // Keep expiration timestamp preview fresh while on Step 3.
  useEffect(() => {
    if (!open || currentStep !== 2) return;
    setNowMs(Date.now());
    const id = window.setInterval(() => setNowMs(Date.now()), 30_000);
    return () => window.clearInterval(id);
  }, [open, currentStep]);

  // Scroll step body back to top on step change.
  useEffect(() => {
    bodyRef.current?.scrollTo({ top: 0 });
  }, [currentStep]);

  // Fetch Bin libraries when dialog opens.
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setLibrariesLoading(true);
    api
      .listBinLibraries(bin.id)
      .then((libs) => {
        if (!cancelled) setBinLibraries(libs);
      })
      .catch(() => {
        if (!cancelled) setBinLibraries([]);
      })
      .finally(() => {
        if (!cancelled) setLibrariesLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, bin.id]);

  // Clear selected libraries when switching target member.
  useEffect(() => {
    setAddLibraryIds([]);
  }, [selectedMemberId]);

  // Load member profiles when in title_unlock mode or member changes.
  useEffect(() => {
    if (!open || kind !== "title_unlock" || !selectedMemberId) {
      return;
    }
    let cancelled = false;
    setProfilesLoading(true);
    setProfiles([]);
    setSelectedProfileId("");
    api
      .listMemberProfiles(bin.id, selectedMemberId)
      .then((items) => {
        if (cancelled) return;
        setProfiles(items);
        // Prefer a restricted / child profile if one exists.
        const restricted = items.find((p) => p.is_child || Boolean(p.max_content_rating));
        setSelectedProfileId((restricted ?? items[0])?.id ?? "");
      })
      .catch(() => {
        if (!cancelled) setProfiles([]);
      })
      .finally(() => {
        if (!cancelled) setProfilesLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, kind, bin.id, selectedMemberId]);

  // Debounced catalog search when in title_unlock mode.
  useEffect(() => {
    if (!open || kind !== "title_unlock") return;
    const q = catalogQuery.trim();
    if (!q) {
      setCatalogResults([]);
      setCatalogLoading(false);
      return;
    }
    let cancelled = false;
    setCatalogLoading(true);
    const timer = window.setTimeout(() => {
      api
        .searchBinCatalog(bin.id, q)
        .then((items) => {
          if (!cancelled) setCatalogResults(items.slice(0, 12));
        })
        .catch(() => {
          if (!cancelled) setCatalogResults([]);
        })
        .finally(() => {
          if (!cancelled) setCatalogLoading(false);
        });
    }, 250);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [open, kind, bin.id, catalogQuery]);

  const memberLibraryIdSet = useMemo(() => {
    const ids = selectedMember?.effective_policy?.library_ids ?? [];
    return new Set(ids);
  }, [selectedMember]);

  const availableLibrariesToAdd = useMemo(() => {
    if (memberLibraryIdSet.size === 0) return binLibraries;
    return binLibraries.filter((lib) => !memberLibraryIdSet.has(lib.id));
  }, [binLibraries, memberLibraryIdSet]);

  function toggleLibrary(libId: string) {
    setAddLibraryIds((prev) =>
      prev.includes(libId) ? prev.filter((id) => id !== libId) : [...prev, libId],
    );
  }

  function switchKind(nextKind: "title_unlock" | "policy_boost") {
    if (nextKind === kind) return;
    setKind(nextKind);
    setMaxReachedStep(0);
  }

  const resolvedPolicyOverrides = useMemo<TimedPassOverrideSpec>(() => {
    const overrides: TimedPassOverrideSpec = {};
    if (addLibraryIds.length > 0) {
      overrides.add_library_ids = addLibraryIds;
      overrides.add_library_names = addLibraryIds
        .map((id) => binLibraries.find((l) => l.id === id)?.name)
        .filter((n): n is string => Boolean(n));
    }
    if (boostTranscode && parent.transcode_allowed) {
      overrides.transcode_allowed = true;
    }
    if (boostDownload && parent.download_allowed) {
      overrides.download_allowed = true;
    }
    if (boostRequests && parent.requests_allowed) {
      overrides.requests_allowed = true;
    }
    const parsedStreams = parseOptionalInt(boostMaxStreams);
    if (parsedStreams !== null) {
      overrides.max_streams =
        parent.group_max_streams > 0
          ? Math.min(parsedStreams, parent.group_max_streams)
          : parsedStreams;
    }
    const parsedTx = parseOptionalInt(boostMaxTranscodes);
    if (parsedTx !== null) {
      overrides.max_transcodes =
        parent.group_max_transcodes > 0
          ? Math.min(parsedTx, parent.group_max_transcodes)
          : parsedTx;
    }
    const parsedPrio = parseOptionalInt(boostPriority);
    if (parsedPrio !== null) {
      overrides.stream_priority = parsedPrio;
    }
    if (boostQuality !== "__unchanged__") {
      overrides.max_playback_quality = boostQuality;
    }
    if (boostGroupId !== "__unchanged__") {
      const targetGroup = allGroups.find((g) => g.id === boostGroupId);
      overrides.access_group_id = Number(boostGroupId);
      if (targetGroup) overrides.access_group_name = targetGroup.name;
    }
    return overrides;
  }, [
    addLibraryIds,
    binLibraries,
    boostTranscode,
    boostDownload,
    boostRequests,
    boostMaxStreams,
    boostMaxTranscodes,
    boostPriority,
    boostQuality,
    boostGroupId,
    parent,
    allGroups,
  ]);

  const policySummaryPills = useMemo(() => {
    const items: string[] = [];
    if (resolvedPolicyOverrides.add_library_names?.length) {
      items.push(
        `+${resolvedPolicyOverrides.add_library_names.length} ${resolvedPolicyOverrides.add_library_names.length === 1 ? "Library" : "Libraries"}: ${resolvedPolicyOverrides.add_library_names.join(", ")}`,
      );
    } else if (resolvedPolicyOverrides.add_library_ids?.length) {
      items.push(`+${resolvedPolicyOverrides.add_library_ids.length} Libraries`);
    }
    if (resolvedPolicyOverrides.transcode_allowed) items.push("Allow Transcoding");
    if (resolvedPolicyOverrides.download_allowed) items.push("Offline Downloads");
    if (resolvedPolicyOverrides.requests_allowed) items.push("Media Requests");
    if (resolvedPolicyOverrides.max_streams !== undefined && resolvedPolicyOverrides.max_streams !== null) {
      items.push(`Max Streams: ${resolvedPolicyOverrides.max_streams}`);
    }
    if (
      resolvedPolicyOverrides.max_transcodes !== undefined &&
      resolvedPolicyOverrides.max_transcodes !== null
    ) {
      items.push(`Max Transcodes: ${resolvedPolicyOverrides.max_transcodes}`);
    }
    if (
      resolvedPolicyOverrides.stream_priority !== undefined &&
      resolvedPolicyOverrides.stream_priority !== null
    ) {
      items.push(`VIP Priority: P${resolvedPolicyOverrides.stream_priority}`);
    }
    if (resolvedPolicyOverrides.max_playback_quality) {
      items.push(`Quality: ${formatQuality(resolvedPolicyOverrides.max_playback_quality)}`);
    }
    if (resolvedPolicyOverrides.access_group_name) {
      items.push(`Group: ${resolvedPolicyOverrides.access_group_name}`);
    }
    return items;
  }, [resolvedPolicyOverrides]);

  const hasAnyPolicyOverride = policySummaryPills.length > 0;

  // Duration calculation (hours + minutes -> fractional duration_hours supported by backend 0.25..720)
  const rawHours = customHours.trim() === "" ? 0 : Number.parseInt(customHours, 10);
  const rawMinutes = customMinutes.trim() === "" ? 0 : Number.parseInt(customMinutes, 10);
  const durationPartsValid =
    Number.isInteger(rawHours) &&
    rawHours >= 0 &&
    Number.isInteger(rawMinutes) &&
    rawMinutes >= 0 &&
    rawMinutes <= 59;
  const totalDurationHours = durationPartsValid
    ? Math.round((rawHours + rawMinutes / 60) * 10000) / 10000
    : 0;
  const durationValid =
    durationPartsValid && totalDurationHours >= 0.25 && totalDurationHours <= 720;

  const step1Valid =
    selectedMember !== null &&
    (kind === "policy_boost" || (!profilesLoading && selectedProfileId.length > 0));
  const step2Valid =
    kind === "title_unlock" ? selectedTitle !== null : hasAnyPolicyOverride;
  const step3Valid = durationValid;

  const selectedProfileUnrestricted =
    selectedProfile !== null &&
    !selectedProfile.is_child &&
    !selectedProfile.max_content_rating &&
    !selectedProfile.max_advisory_age;

  function validateStep(stepIndex: number): boolean {
    if (stepIndex === 0) {
      if (!selectedMember) {
        toast.error("Select a Bin member.");
        return false;
      }
      if (kind === "title_unlock" && !selectedProfileId) {
        toast.error("Select a member profile to unlock a title for.");
        return false;
      }
      return true;
    }
    if (stepIndex === 1) {
      if (kind === "title_unlock" && !selectedTitle) {
        toast.error("Search and select a movie or series to unlock.");
        return false;
      }
      if (kind === "policy_boost" && !hasAnyPolicyOverride) {
        toast.error("Select at least one temporary policy, library, or group override.");
        return false;
      }
      return true;
    }
    if (stepIndex === 2) {
      if (!durationValid) {
        toast.error("Duration must be between 15 minutes and 30 days (720 hours).");
        return false;
      }
      return true;
    }
    return true;
  }

  function handleNext() {
    if (!validateStep(currentStep)) return;
    const next = Math.min(currentStep + 1, TIMED_PASS_STEPS.length - 1);
    setCurrentStep(next);
    setMaxReachedStep((prev) => Math.max(prev, next));
  }

  function handleBack() {
    setCurrentStep((prev) => Math.max(0, prev - 1));
  }

  function handleSelectStep(targetStep: number) {
    if (targetStep === currentStep) return;
    if (targetStep < currentStep) {
      setCurrentStep(targetStep);
      return;
    }
    for (let i = currentStep; i < targetStep; i++) {
      if (!validateStep(i)) return;
    }
    setCurrentStep(targetStep);
  }

  async function submitForm() {
    if (!validateStep(0)) {
      setCurrentStep(0);
      return;
    }
    if (!validateStep(1)) {
      setCurrentStep(1);
      return;
    }
    if (!validateStep(2)) {
      setCurrentStep(2);
      return;
    }
    if (!selectedMember) return;

    let payload: TimedPassCreateInput;

    if (kind === "title_unlock") {
      if (!selectedTitle) return;
      payload = {
        user_id: Number(selectedMember.id),
        profile_id: selectedProfileId,
        kind: "title_unlock",
        duration_hours: totalDurationHours,
        label: label.trim() || `Unlock: ${selectedTitle.title}`,
        reason: reason.trim() || undefined,
        title_id: selectedTitle.content_id,
        title_name: selectedTitle.title,
        title_rating: selectedTitle.content_rating || undefined,
      };
    } else {
      payload = {
        user_id: Number(selectedMember.id),
        kind: "policy_boost",
        duration_hours: totalDurationHours,
        label: label.trim() || undefined,
        reason: reason.trim() || undefined,
        overrides: resolvedPolicyOverrides,
      };
    }

    setSaving(true);
    try {
      const created = await api.createBinTimedPass(bin.id, payload);
      toast.success(`Granted timed pass "${created.label}" to ${created.username}.`);
      onOpenChange(false);
      await onCreated();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to grant timed pass."));
    } finally {
      setSaving(false);
    }
  }

  function handleFormSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (currentStep < TIMED_PASS_STEPS.length - 1) {
      handleNext();
      return;
    }
    void submitForm();
  }

  const canAdvanceCurrent =
    currentStep === 0 ? step1Valid : currentStep === 1 ? step2Valid : step1Valid && step2Valid && step3Valid;

  const expirationPreview = durationValid
    ? formatExpirationTimestamp(nowMs, totalDurationHours)
    : null;

  function applyIntentPreset(
    nextIntent: "title_tonight" | "trip_downloads" | "stream_boost" | "advanced_policy",
  ) {
    setIntent(nextIntent);
    if (nextIntent === "title_tonight") {
      switchKind("title_unlock");
      setCustomHours("4");
      setCustomMinutes("0");
      setReason((prev) => prev || "Temporary title permission");
      return;
    }
    switchKind("policy_boost");
    setAddLibraryIds([]);
    setBoostTranscode(false);
    setBoostDownload(false);
    setBoostRequests(false);
    setBoostMaxStreams("");
    setBoostMaxTranscodes("");
    setBoostPriority("");
    setBoostQuality("__unchanged__");
    setBoostGroupId("__unchanged__");
    if (nextIntent === "trip_downloads") {
      setBoostDownload(true);
      setCustomHours("168");
      setCustomMinutes("0");
      setLabel("Trip offline downloads");
      setReason("Offline downloads for a trip");
    } else if (nextIntent === "stream_boost") {
      const curStreams = selectedMember?.effective_policy?.max_streams ?? 1;
      const cap = parent.group_max_streams > 0 ? parent.group_max_streams : Math.max(curStreams + 1, 2);
      const nextStreams = Math.min(Math.max(curStreams + 1, 2), cap);
      setBoostMaxStreams(String(nextStreams));
      setCustomHours("24");
      setCustomMinutes("0");
      setLabel("Temporary stream boost");
      setReason("Extra simultaneous stream");
    } else {
      setCustomHours("24");
      setCustomMinutes("0");
      setLabel("");
      setReason("");
    }
  }

  // Live before/after effect preview on Step 3 (HH-15)
  useEffect(() => {
    if (!open || currentStep !== 2 || !selectedMember || !durationValid) {
      return;
    }
    if (kind === "title_unlock" && (!selectedProfileId || !selectedTitle)) {
      return;
    }
    if (kind === "policy_boost" && !hasAnyPolicyOverride) {
      return;
    }
    const controller = new AbortController();
    setPreviewLoading(true);
    const payload: TimedPassCreateInput =
      kind === "title_unlock" && selectedTitle
        ? {
            user_id: Number(selectedMember.id),
            profile_id: selectedProfileId,
            kind: "title_unlock",
            duration_hours: totalDurationHours,
            label: label.trim() || `Unlock: ${selectedTitle.title}`,
            reason: reason.trim() || undefined,
            title_id: selectedTitle.content_id,
            title_name: selectedTitle.title,
            title_rating: selectedTitle.content_rating || undefined,
          }
        : {
            user_id: Number(selectedMember.id),
            kind: "policy_boost",
            duration_hours: totalDurationHours,
            label: label.trim() || undefined,
            reason: reason.trim() || undefined,
            overrides: resolvedPolicyOverrides,
          };
    api
      .previewBinTimedPass(bin.id, payload, { signal: controller.signal })
      .then((res) => {
        if (!controller.signal.aborted) setPreviewData(res);
      })
      .catch(() => {
        if (!controller.signal.aborted) setPreviewData(null);
      })
      .finally(() => {
        if (!controller.signal.aborted) setPreviewLoading(false);
      });
    return () => controller.abort();
  }, [
    open,
    currentStep,
    bin.id,
    selectedMember,
    kind,
    selectedProfileId,
    selectedTitle,
    totalDurationHours,
    durationValid,
    hasAnyPolicyOverride,
    resolvedPolicyOverrides,
    label,
    reason,
  ]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <div className="border-border bg-card/50 shrink-0 border-b px-6 pt-5 pb-4">
          <DialogHeader className="mb-3.5 text-start">
            <DialogTitle className="flex items-center gap-2 text-base font-semibold">
              <Timer className="text-primary h-4.5 w-4.5 shrink-0" />
              Grant {terms.pass_singular}
            </DialogTitle>
            <DialogDescription className="sr-only">
              Step-by-step wizard to grant a temporary title unlock or policy boost in this{" "}
              {terms.group_singular}.
            </DialogDescription>
          </DialogHeader>
          {eligibleMembers.length > 0 && (
            <WizardStepper
              steps={TIMED_PASS_STEPS}
              currentStep={currentStep}
              allowJumpAll={false}
              maxReachedStep={maxReachedStep}
              onSelectStep={handleSelectStep}
            />
          )}
        </div>

        {eligibleMembers.length === 0 ? (
          <div className="flex flex-col gap-4 px-6 py-6">
            <div className="border-border bg-surface/50 text-muted-foreground rounded-xl border p-6 text-center text-sm">
              Add at least one non-admin Bin member before granting a timed pass.
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                Close
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <form onSubmit={handleFormSubmit} className="flex min-h-0 flex-1 flex-col">
            <div ref={bodyRef} className="overlay-scroll min-h-0 flex-1 overflow-y-auto px-6 py-5">
              {/* STEP 1 · PERSON-FOCUSED TEMPORARY ACCESS INTENT */}
              {currentStep === 0 && (
                <div className="flex flex-col gap-5">
                  <div className="flex flex-col gap-2">
                    <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      What kind of temporary access?
                    </Label>
                    <div
                      role="group"
                      aria-label="Temporary access intent"
                      className="grid gap-3 sm:grid-cols-2"
                    >
                      {canTitleUnlock && (
                        <button
                          type="button"
                          aria-pressed={intent === "title_tonight"}
                          onClick={() => applyIntentPreset("title_tonight")}
                          className={cn(
                            "flex items-start gap-3 rounded-xl border p-3.5 text-start transition-all",
                            intent === "title_tonight"
                              ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                              : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                          )}
                        >
                          <div
                            className={cn(
                              "mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border",
                              intent === "title_tonight"
                                ? "border-primary/40 bg-primary/15 text-primary"
                                : "border-border bg-secondary/70 text-muted-foreground",
                            )}
                          >
                            <Unlock className="h-4.5 w-4.5" />
                          </div>
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center justify-between gap-2">
                              <span className="text-sm font-semibold">Allow a title until tonight</span>
                              <span
                                className={cn(
                                  "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
                                  intent === "title_tonight"
                                    ? "border-primary bg-primary text-primary-foreground"
                                    : "border-border",
                                )}
                              >
                                {intent === "title_tonight" && <Check className="h-2.5 w-2.5" />}
                              </span>
                            </div>
                            <p className="text-muted-foreground mt-1 text-xs leading-relaxed">
                              Single profile only · Unlocks one title without changing{" "}
                              {terms.schedules.toLowerCase()} or daily watch limits.
                            </p>
                          </div>
                        </button>
                      )}

                      <button
                        type="button"
                        aria-pressed={intent === "trip_downloads"}
                        disabled={!parent.download_allowed}
                        onClick={() => applyIntentPreset("trip_downloads")}
                        className={cn(
                          "flex items-start gap-3 rounded-xl border p-3.5 text-start transition-all disabled:cursor-not-allowed disabled:opacity-55",
                          intent === "trip_downloads"
                            ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                            : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                        )}
                      >
                        <div
                          className={cn(
                            "mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border",
                            intent === "trip_downloads"
                              ? "border-primary/40 bg-primary/15 text-primary"
                              : "border-border bg-secondary/70 text-muted-foreground",
                          )}
                        >
                          <Download className="h-4.5 w-4.5" />
                        </div>
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center justify-between gap-2">
                            <span className="text-sm font-semibold">Allow downloads for a trip</span>
                            <span
                              className={cn(
                                "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
                                intent === "trip_downloads"
                                  ? "border-primary bg-primary text-primary-foreground"
                                  : "border-border",
                              )}
                            >
                              {intent === "trip_downloads" && <Check className="h-2.5 w-2.5" />}
                            </span>
                          </div>
                          <p className="text-muted-foreground mt-1 text-xs leading-relaxed">
                            {parent.download_allowed
                              ? "Whole account · Temporarily enables offline downloads, then reverts automatically."
                              : "Downloads are disabled by this Bin's server ceiling."}
                          </p>
                        </div>
                      </button>

                      <button
                        type="button"
                        aria-pressed={intent === "stream_boost"}
                        onClick={() => applyIntentPreset("stream_boost")}
                        className={cn(
                          "flex items-start gap-3 rounded-xl border p-3.5 text-start transition-all",
                          intent === "stream_boost"
                            ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                            : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                        )}
                      >
                        <div
                          className={cn(
                            "mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border",
                            intent === "stream_boost"
                              ? "border-primary/40 bg-primary/15 text-primary"
                              : "border-border bg-secondary/70 text-muted-foreground",
                          )}
                        >
                          <Tv className="h-4.5 w-4.5" />
                        </div>
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center justify-between gap-2">
                            <span className="text-sm font-semibold">Temporary stream boost</span>
                            <span
                              className={cn(
                                "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
                                intent === "stream_boost"
                                  ? "border-primary bg-primary text-primary-foreground"
                                  : "border-border",
                              )}
                            >
                              {intent === "stream_boost" && <Check className="h-2.5 w-2.5" />}
                            </span>
                          </div>
                          <p className="text-muted-foreground mt-1 text-xs leading-relaxed">
                            Whole account · Temporarily raises simultaneous screen limit within this
                            Bin&apos;s ceiling.
                          </p>
                        </div>
                      </button>

                      <button
                        type="button"
                        aria-pressed={intent === "advanced_policy"}
                        onClick={() => applyIntentPreset("advanced_policy")}
                        className={cn(
                          "flex items-start gap-3 rounded-xl border p-3.5 text-start transition-all",
                          intent === "advanced_policy"
                            ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                            : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                        )}
                      >
                        <div
                          className={cn(
                            "mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border",
                            intent === "advanced_policy"
                              ? "border-primary/40 bg-primary/15 text-primary"
                              : "border-border bg-secondary/70 text-muted-foreground",
                          )}
                        >
                          <SlidersHorizontal className="h-4.5 w-4.5" />
                        </div>
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center justify-between gap-2">
                            <span className="text-sm font-semibold">Advanced Policy Overrides</span>
                            <span
                              className={cn(
                                "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
                                intent === "advanced_policy"
                                  ? "border-primary bg-primary text-primary-foreground"
                                  : "border-border",
                              )}
                            >
                              {intent === "advanced_policy" && <Check className="h-2.5 w-2.5" />}
                            </span>
                          </div>
                          <p className="text-muted-foreground mt-1 text-xs leading-relaxed">
                            Whole account · Add temporary libraries, quality, transcode, or{" "}
                            {terms.subgroup_singular} overrides.
                          </p>
                        </div>
                      </button>
                    </div>

                    <div className="border-border/80 bg-surface/40 text-muted-foreground flex items-start gap-2 rounded-lg border px-3 py-2 text-xs">
                      <Info className="text-primary mt-0.5 h-3.5 w-3.5 shrink-0" />
                      <span>
                        {kind === "title_unlock" ? (
                          <>
                            <strong className="text-foreground">Profile-scoped title permission:</strong>{" "}
                            Affects only the selected profile and does <strong>not</strong> extend{" "}
                            {terms.schedule_closed.toLowerCase()} or daily watch limits.
                          </>
                        ) : (
                          <>
                            <strong className="text-foreground">Account-wide capability override:</strong>{" "}
                            Applies to every profile on the chosen account and does <strong>not</strong>{" "}
                            override {terms.schedule_closed.toLowerCase()} or watch-time rules.
                          </>
                        )}
                      </span>
                    </div>
                  </div>

                  {/* Recipient Selectors */}
                  <div className="border-border bg-surface/40 flex flex-col gap-4 rounded-xl border p-4">
                    <span className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      Recipient
                    </span>

                    <div
                      className={cn(
                        "grid gap-4",
                        kind === "title_unlock" ? "sm:grid-cols-2" : "",
                      )}
                    >
                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="tp-member">Bin Member</Label>
                        <Select value={selectedMemberId} onValueChange={setSelectedMemberId}>
                          <SelectTrigger id="tp-member">
                            <SelectValue placeholder="Choose a member" />
                          </SelectTrigger>
                          <SelectContent>
                            {eligibleMembers.map((m) => (
                              <SelectItem key={m.id} value={m.id}>
                                {m.username} ({m.sub_group_name || parent.name})
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>

                      {kind === "title_unlock" && (
                        <div className="flex flex-col gap-1.5">
                          <Label htmlFor="tp-profile">Profile</Label>
                          <Select
                            value={selectedProfileId}
                            onValueChange={setSelectedProfileId}
                            disabled={profilesLoading || profiles.length === 0}
                          >
                            <SelectTrigger id="tp-profile">
                              <SelectValue
                                placeholder={
                                  profilesLoading
                                    ? "Loading profiles..."
                                    : profiles.length === 0
                                      ? "No profiles found"
                                      : "Choose a profile"
                                }
                              />
                            </SelectTrigger>
                            <SelectContent>
                              {profiles.map((p) => {
                                const tags: string[] = [];
                                if (p.is_child) tags.push("Restricted");
                                if (p.max_content_rating) tags.push(`Max ${p.max_content_rating}`);
                                else if (p.max_advisory_age)
                                  tags.push(`Age ${p.max_advisory_age}+`);
                                return (
                                  <SelectItem key={p.id} value={p.id}>
                                    {p.name}
                                    {tags.length > 0
                                      ? ` (${tags.join(" · ")})`
                                      : " (No rating cap)"}
                                  </SelectItem>
                                );
                              })}
                            </SelectContent>
                          </Select>
                        </div>
                      )}
                    </div>

                    {kind === "policy_boost" && selectedMember && (
                      <div className="flex flex-wrap items-center gap-1.5 text-xs">
                        <span className="text-muted-foreground">Current access:</span>
                        <Badge variant="outline">
                          {selectedMember.sub_group_name || parent.name}
                        </Badge>
                        <Badge variant="secondary" className="tabular-nums">
                          {formatLimit(selectedMember.effective_policy.max_streams, "str")}
                        </Badge>
                        <Badge variant="secondary" className="tabular-nums">
                          P{selectedMember.effective_policy.stream_priority}
                        </Badge>
                        <Badge variant="secondary">
                          {formatQuality(selectedMember.effective_policy.max_playback_quality)}
                        </Badge>
                      </div>
                    )}

                    {kind === "title_unlock" && selectedProfileUnrestricted && (
                      <div className="border-info/30 bg-info/10 text-info-label flex items-start gap-2 rounded-lg border px-3 py-2 text-xs">
                        <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                        <span>
                          <strong>{selectedProfile?.name}</strong> currently has no maturity rating
                          limits set. Title unlocks are most useful on profiles with a content
                          rating cap or Restricted mode.
                        </span>
                      </div>
                    )}
                  </div>
                </div>
              )}

              {/* STEP 2 · WHAT TO UNLOCK */}
              {currentStep === 1 && kind === "title_unlock" && (
                <div className="flex flex-col gap-4">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="tp-catalog-search">Search Bin Catalog</Label>
                    <div className="relative">
                      <Search className="text-muted-foreground pointer-events-none absolute start-3 top-1/2 h-4 w-4 -translate-y-1/2" />
                      <Input
                        id="tp-catalog-search"
                        value={catalogQuery}
                        onChange={(e) => setCatalogQuery(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter") e.preventDefault();
                        }}
                        placeholder="Search for a movie or series (e.g. Jurassic Park, Spider-Man)..."
                        className="ps-9 pe-9"
                      />
                      {catalogLoading ? (
                        <Loader2 className="text-muted-foreground absolute end-3 top-1/2 h-4 w-4 -translate-y-1/2 animate-spin" />
                      ) : catalogQuery.length > 0 ? (
                        <button
                          type="button"
                          aria-label="Clear search"
                          onClick={() => setCatalogQuery("")}
                          className="text-muted-foreground hover:text-foreground absolute end-2.5 top-1/2 -translate-y-1/2 rounded p-0.5"
                        >
                          <X className="h-3.5 w-3.5" />
                        </button>
                      ) : null}
                    </div>
                  </div>

                  {selectedTitle && (
                    <div className="border-primary/45 bg-primary/10 flex items-center justify-between gap-3 rounded-xl border p-3">
                      <div className="flex min-w-0 items-center gap-3">
                        <CatalogPoster
                          item={selectedTitle}
                          failed={Boolean(failedPosterIds[selectedTitle.content_id])}
                          onError={() =>
                            setFailedPosterIds((prev) => ({
                              ...prev,
                              [selectedTitle.content_id]: true,
                            }))
                          }
                        />
                        <div className="min-w-0">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <Badge variant="info" className="px-1.5 py-0 text-[0.625rem]">
                              Selected
                            </Badge>
                            <span className="truncate text-sm font-semibold">
                              {selectedTitle.title}
                            </span>
                            {selectedTitle.year ? (
                              <span className="text-muted-foreground text-xs tabular-nums">
                                ({selectedTitle.year})
                              </span>
                            ) : null}
                            {selectedTitle.content_rating && (
                              <Badge variant="warning" className="text-[0.65rem]">
                                {selectedTitle.content_rating}
                              </Badge>
                            )}
                          </div>
                          <div className="text-muted-foreground mt-0.5 text-xs capitalize">
                            {selectedTitle.type || "Title"} · will be unlocked for{" "}
                            <span className="text-foreground font-medium">
                              {selectedProfile?.name || selectedMember?.username}
                            </span>
                          </div>
                        </div>
                      </div>
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label="Clear selected title"
                        onClick={() => setSelectedTitle(null)}
                      >
                        <X className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  )}

                  {catalogQuery.trim().length === 0 ? (
                    <div className="border-border bg-surface/40 text-muted-foreground flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed px-4 py-10 text-center">
                      <Film className="h-6 w-6 opacity-60" />
                      <p className="text-xs">
                        Type a movie or series name above to search libraries available to{" "}
                        <strong className="text-foreground">{parent.name}</strong>.
                      </p>
                    </div>
                  ) : !catalogLoading && catalogResults.length === 0 ? (
                    <div className="border-border bg-surface/40 text-muted-foreground rounded-xl border px-4 py-8 text-center text-xs">
                      No matching movies or series found in this Bin&apos;s libraries.
                    </div>
                  ) : catalogResults.length > 0 ? (
                    <div className="overlay-scroll grid max-h-72 gap-2 overflow-y-auto pr-0.5 sm:grid-cols-2">
                      {catalogResults.map((item) => {
                        const isPicked = selectedTitle?.content_id === item.content_id;
                        return (
                          <button
                            key={item.content_id}
                            type="button"
                            aria-pressed={isPicked}
                            onClick={() => setSelectedTitle(item)}
                            className={cn(
                              "flex items-center gap-3 rounded-xl border p-2.5 text-start transition-all",
                              isPicked
                                ? "border-primary bg-primary/12 text-foreground shadow-2xs"
                                : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                            )}
                          >
                            <CatalogPoster
                              item={item}
                              failed={Boolean(failedPosterIds[item.content_id])}
                              onError={() =>
                                setFailedPosterIds((prev) => ({
                                  ...prev,
                                  [item.content_id]: true,
                                }))
                              }
                            />
                            <div className="min-w-0 flex-1">
                              <div className="truncate text-xs font-semibold">{item.title}</div>
                              <div className="text-muted-foreground mt-0.5 flex flex-wrap items-center gap-1.5 text-[0.68rem]">
                                <span className="capitalize">{item.type || "Media"}</span>
                                {item.year ? <span className="tabular-nums">· {item.year}</span> : null}
                                {item.content_rating && (
                                  <Badge variant="outline" className="px-1.5 py-0 text-[0.62rem]">
                                    {item.content_rating}
                                  </Badge>
                                )}
                              </div>
                            </div>
                            <span
                              className={cn(
                                "flex h-5 w-5 shrink-0 items-center justify-center rounded-full border",
                                isPicked
                                  ? "border-primary bg-primary text-primary-foreground"
                                  : "border-border/80",
                              )}
                            >
                              {isPicked && <Check className="h-3 w-3" />}
                            </span>
                          </button>
                        );
                      })}
                    </div>
                  ) : null}
                </div>
              )}

              {currentStep === 1 && kind === "policy_boost" && (
                <div className="flex flex-col gap-5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      Temporary Overrides (clamped to {parent.name} ceilings)
                    </span>
                    <Badge
                      variant={hasAnyPolicyOverride ? "info" : "outline"}
                      className="tabular-nums"
                    >
                      {policySummaryPills.length}{" "}
                      {policySummaryPills.length === 1 ? "override" : "overrides"} active
                    </Badge>
                  </div>

                  {/* Temporarily Add Libraries (left-aligned Checkboxes) */}
                  <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-4">
                    <div className="flex items-center justify-between gap-2">
                      <span className="flex items-center gap-1.5 text-xs font-semibold">
                        <Library className="text-muted-foreground h-3.5 w-3.5" />
                        Add Libraries
                      </span>
                      {addLibraryIds.length > 0 && (
                        <Badge variant="info" className="tabular-nums">
                          +{addLibraryIds.length} selected
                        </Badge>
                      )}
                    </div>

                    {librariesLoading ? (
                      <div className="text-muted-foreground flex items-center gap-1.5 text-xs">
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        Loading Bin libraries...
                      </div>
                    ) : availableLibrariesToAdd.length === 0 ? (
                      <p className="text-muted-foreground text-xs">
                        {binLibraries.length === 0
                          ? "No additional Bin libraries found."
                          : `${selectedMember?.username ?? "This member"} already has access to all libraries in ${parent.name}.`}
                      </p>
                    ) : (
                      <div className="grid gap-2 sm:grid-cols-2">
                        {availableLibrariesToAdd.map((lib) => {
                          const checked = addLibraryIds.includes(lib.id);
                          const cbId = `tp-lib-${lib.id}`;
                          return (
                            <label
                              key={lib.id}
                              htmlFor={cbId}
                              className={cn(
                                "flex cursor-pointer items-center gap-2.5 rounded-lg border px-3 py-2 text-xs transition-colors",
                                checked
                                  ? "border-primary/60 bg-primary/10 text-foreground"
                                  : "border-border bg-background/60 text-foreground hover:bg-accent/60",
                              )}
                            >
                              <Checkbox
                                id={cbId}
                                checked={checked}
                                onCheckedChange={() => toggleLibrary(lib.id)}
                              />
                              <span className="min-w-0 flex-1 truncate font-medium">
                                {lib.name}
                              </span>
                              {lib.type && (
                                <Badge variant="outline" className="px-1.5 py-0 text-[0.62rem] uppercase">
                                  {lib.type}
                                </Badge>
                              )}
                            </label>
                          );
                        })}
                      </div>
                    )}
                  </div>

                  {/* Permission Switches — LEFT aligned */}
                  <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-4">
                    <span className="text-xs font-semibold">Feature Permissions</span>
                    <div className="grid gap-3.5 sm:grid-cols-3">
                      <div
                        className={cn(
                          "flex items-start gap-2.5",
                          !parent.transcode_allowed && "opacity-55",
                        )}
                      >
                        <Switch
                          id="tp-boost-tx"
                          checked={boostTranscode && parent.transcode_allowed}
                          disabled={!parent.transcode_allowed}
                          onCheckedChange={setBoostTranscode}
                          className="mt-0.5 shrink-0"
                        />
                        <div className="flex flex-col gap-0.5">
                          <Label
                            htmlFor="tp-boost-tx"
                            className={cn(
                              "text-xs font-medium",
                              parent.transcode_allowed ? "cursor-pointer" : "cursor-not-allowed",
                            )}
                          >
                            Allow Transcoding
                          </Label>
                          <p className="text-muted-foreground text-[0.68rem]">
                            {parent.transcode_allowed
                              ? "Enable video transcoding"
                              : "Blocked by Bin"}
                          </p>
                        </div>
                      </div>

                      <div
                        className={cn(
                          "flex items-start gap-2.5",
                          !parent.download_allowed && "opacity-55",
                        )}
                      >
                        <Switch
                          id="tp-boost-dl"
                          checked={boostDownload && parent.download_allowed}
                          disabled={!parent.download_allowed}
                          onCheckedChange={setBoostDownload}
                          className="mt-0.5 shrink-0"
                        />
                        <div className="flex flex-col gap-0.5">
                          <Label
                            htmlFor="tp-boost-dl"
                            className={cn(
                              "text-xs font-medium",
                              parent.download_allowed ? "cursor-pointer" : "cursor-not-allowed",
                            )}
                          >
                            Offline Downloads
                          </Label>
                          <p className="text-muted-foreground text-[0.68rem]">
                            {parent.download_allowed
                              ? "Allow device downloads"
                              : "Blocked by Bin"}
                          </p>
                        </div>
                      </div>

                      <div
                        className={cn(
                          "flex items-start gap-2.5",
                          !parent.requests_allowed && "opacity-55",
                        )}
                      >
                        <Switch
                          id="tp-boost-req"
                          checked={boostRequests && parent.requests_allowed}
                          disabled={!parent.requests_allowed}
                          onCheckedChange={setBoostRequests}
                          className="mt-0.5 shrink-0"
                        />
                        <div className="flex flex-col gap-0.5">
                          <Label
                            htmlFor="tp-boost-req"
                            className={cn(
                              "text-xs font-medium",
                              parent.requests_allowed ? "cursor-pointer" : "cursor-not-allowed",
                            )}
                          >
                            Media Requests
                          </Label>
                          <p className="text-muted-foreground text-[0.68rem]">
                            {parent.requests_allowed
                              ? "Allow filing requests"
                              : "Blocked by Bin"}
                          </p>
                        </div>
                      </div>
                    </div>
                  </div>

                  {/* Streams, Transcodes, VIP Priority & Quality/Group */}
                  <div className="border-border bg-surface/40 flex flex-col gap-4 rounded-xl border p-4">
                    <span className="text-xs font-semibold">
                      Stream Caps, Priority &amp; Quality
                    </span>

                    <div className="grid gap-3.5 sm:grid-cols-3">
                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="tp-streams" className="text-xs">
                          Temp Max Streams
                        </Label>
                        <Input
                          id="tp-streams"
                          type="number"
                          min={1}
                          max={parent.group_max_streams > 0 ? parent.group_max_streams : undefined}
                          value={boostMaxStreams}
                          onChange={(e) => setBoostMaxStreams(e.target.value)}
                          placeholder="Unchanged"
                        />
                        <span className="text-muted-foreground text-[0.68rem]">
                          Bin cap: {formatLimit(parent.group_max_streams)}
                        </span>
                      </div>

                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="tp-tx" className="text-xs">
                          Temp Max Transcodes
                        </Label>
                        <Input
                          id="tp-tx"
                          type="number"
                          min={1}
                          max={
                            parent.group_max_transcodes > 0
                              ? parent.group_max_transcodes
                              : undefined
                          }
                          value={boostMaxTranscodes}
                          onChange={(e) => setBoostMaxTranscodes(e.target.value)}
                          placeholder="Unchanged"
                          disabled={!parent.transcode_allowed}
                        />
                        <span className="text-muted-foreground text-[0.68rem]">
                          Bin cap: {formatLimit(parent.group_max_transcodes)}
                        </span>
                      </div>

                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="tp-prio" className="text-xs">
                          Temp VIP Priority
                        </Label>
                        <Input
                          id="tp-prio"
                          type="number"
                          min={0}
                          max={1000}
                          value={boostPriority}
                          onChange={(e) => setBoostPriority(e.target.value)}
                          placeholder="Unchanged"
                        />
                        <span className="text-muted-foreground text-[0.68rem]">
                          Current: P{selectedMember?.effective_policy.stream_priority ?? 0}
                        </span>
                      </div>
                    </div>

                    <div className="grid gap-3.5 sm:grid-cols-2">
                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="tp-quality" className="text-xs">
                          Temp Playback Quality
                        </Label>
                        <Select value={boostQuality} onValueChange={setBoostQuality}>
                          <SelectTrigger id="tp-quality">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="__unchanged__">
                              Unchanged (
                              {formatQuality(selectedMember?.effective_policy.max_playback_quality)}
                              )
                            </SelectItem>
                            {allowedQualityOptions.map((opt) => (
                              <SelectItem key={opt.value} value={opt.value}>
                                {opt.label}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>

                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="tp-group" className="text-xs">
                          Temp {terms.subgroup_singular} / Group Promotion
                        </Label>
                        <Select value={boostGroupId} onValueChange={setBoostGroupId}>
                          <SelectTrigger id="tp-group">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="__unchanged__">
                              Unchanged ({selectedMember?.sub_group_name || parent.name})
                            </SelectItem>
                            {allGroups.map((grp) => (
                              <SelectItem key={grp.id} value={grp.id}>
                                {grp.name}{" "}
                                {grp.id === parent.id
                                  ? `(Parent ${terms.group_singular})`
                                  : `(${terms.subgroup_singular})`}
                              </SelectItem>
                            ))}
                          </SelectContent>
                        </Select>
                      </div>
                    </div>
                  </div>
                </div>
              )}

              {/* STEP 3 · DURATION & CONFIRM */}
              {currentStep === 2 && (
                <div className="flex flex-col gap-5">
                  {/* Tactile Duration Presets + Custom Hours/Minutes */}
                  <div className="border-border bg-surface/40 flex flex-col gap-3.5 rounded-xl border p-4">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Label className="text-xs font-semibold">Pass Duration</Label>
                      {durationValid && (
                        <Badge variant="secondary" className="tabular-nums">
                          {formatDurationHuman(rawHours, rawMinutes)}
                        </Badge>
                      )}
                    </div>

                    <div className="flex flex-wrap gap-2">
                      {DURATION_PRESETS.map((preset) => {
                        const active =
                          durationPartsValid && rawMinutes === 0 && rawHours === preset.hours;
                        return (
                          <button
                            key={preset.hours}
                            type="button"
                            aria-pressed={active}
                            onClick={() => {
                              setCustomHours(String(preset.hours));
                              setCustomMinutes("0");
                            }}
                            className={cn(
                              "rounded-full border px-3.5 py-1.5 text-xs font-semibold tabular-nums transition-all",
                              active
                                ? "border-primary bg-primary text-primary-foreground shadow-2xs"
                                : "border-border bg-background/70 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            {preset.label}
                          </button>
                        );
                      })}
                    </div>

                    <div className="border-border/60 flex flex-wrap items-center gap-3 border-t pt-3">
                      <span className="text-muted-foreground text-xs font-medium">Custom:</span>
                      <div className="flex items-center gap-1.5">
                        <Input
                          id="tp-hours"
                          type="number"
                          min={0}
                          max={720}
                          value={customHours}
                          onChange={(e) => setCustomHours(e.target.value)}
                          aria-label="Custom hours"
                          className="h-8 w-20 text-xs tabular-nums"
                        />
                        <span className="text-muted-foreground text-xs">hrs</span>
                      </div>
                      <div className="flex items-center gap-1.5">
                        <Input
                          id="tp-minutes"
                          type="number"
                          min={0}
                          max={59}
                          value={customMinutes}
                          onChange={(e) => setCustomMinutes(e.target.value)}
                          aria-label="Custom minutes"
                          className="h-8 w-20 text-xs tabular-nums"
                        />
                        <span className="text-muted-foreground text-xs">min</span>
                      </div>
                    </div>

                    {!durationValid && (
                      <p className="text-destructive text-xs">
                        Duration must be between 15 minutes and 30 days (720 hours).
                      </p>
                    )}
                  </div>

                  {/* Optional Label & Reason */}
                  <div className="grid gap-4 sm:grid-cols-2">
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="tp-label" className="text-xs">
                        Pass Label (optional)
                      </Label>
                      <Input
                        id="tp-label"
                        value={label}
                        onChange={(e) => setLabel(e.target.value)}
                        placeholder={
                          kind === "title_unlock"
                            ? "PG-13 Watch Pass"
                            : "Weekend Trip Downloads"
                        }
                        maxLength={100}
                      />
                    </div>
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="tp-reason" className="text-xs">
                        Reason / Note (optional)
                      </Label>
                      <Input
                        id="tp-reason"
                        value={reason}
                        onChange={(e) => setReason(e.target.value)}
                        placeholder={
                          kind === "title_unlock"
                            ? terms.group_watch_pass
                            : "Flight offline downloads"
                        }
                        maxLength={200}
                      />
                    </div>
                  </div>

                  {/* Auto-Revert Summary Card */}
                  <div className="border-border bg-card/70 flex flex-col gap-3 rounded-xl border p-4">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                        <ShieldCheck className="text-primary h-3.5 w-3.5" />
                        Auto-Revert Summary
                      </span>
                      <Badge variant="info" className="text-[0.68rem]">
                        {kind === "title_unlock" ? "Title Unlock Pass" : "Temporary Policy Boost"}
                      </Badge>
                    </div>

                    <dl className="grid gap-3 text-xs sm:grid-cols-2">
                      <div className="flex flex-col gap-0.5">
                        <dt className="text-muted-foreground">Recipient</dt>
                        <dd className="text-foreground font-semibold">
                          {selectedMember?.username}
                          {kind === "title_unlock" && selectedProfile ? (
                            <span className="text-muted-foreground font-normal">
                              {" "}
                              · Profile: {selectedProfile.name}
                            </span>
                          ) : (
                            <span className="text-muted-foreground font-normal">
                              {" "}
                              · {selectedMember?.sub_group_name || parent.name}
                            </span>
                          )}
                        </dd>
                      </div>

                      <div className="flex flex-col gap-0.5">
                        <dt className="text-muted-foreground">
                          {kind === "title_unlock" ? "Unlocked Title" : "Temporary Upgrades"}
                        </dt>
                        <dd className="text-foreground font-semibold">
                          {kind === "title_unlock" && selectedTitle ? (
                            <span className="inline-flex flex-wrap items-center gap-1.5">
                              <span>{selectedTitle.title}</span>
                              {selectedTitle.year ? (
                                <span className="text-muted-foreground font-normal">
                                  ({selectedTitle.year})
                                </span>
                              ) : null}
                              {selectedTitle.content_rating && (
                                <Badge variant="warning" className="px-1.5 py-0 text-[0.625rem]">
                                  {selectedTitle.content_rating}
                                </Badge>
                              )}
                            </span>
                          ) : (
                            <div className="mt-0.5 flex flex-wrap gap-1">
                              {policySummaryPills.map((pill) => (
                                <Badge
                                  key={pill}
                                  variant="secondary"
                                  className="px-1.5 py-0 text-[0.66rem] font-medium"
                                >
                                  {pill}
                                </Badge>
                              ))}
                            </div>
                          )}
                        </dd>
                      </div>
                    </dl>

                    <div className="border-primary/25 bg-primary/8 flex items-start gap-2.5 rounded-lg border px-3 py-2.5 text-xs">
                      <Clock className="text-primary mt-0.5 h-3.5 w-3.5 shrink-0" />
                      <div className="flex flex-col gap-1">
                        {previewLoading ? (
                          <span className="text-muted-foreground flex items-center gap-1.5">
                            <Loader2 className="h-3 w-3 animate-spin" />
                            Computing before &amp; after effect preview...
                          </span>
                        ) : previewData ? (
                          <>
                            <span className="text-foreground font-semibold">
                              {previewData.summary_line}
                            </span>
                            <div className="text-muted-foreground grid gap-1 pt-0.5 text-[0.7rem]">
                              <div>
                                <strong className="text-foreground/85">Before:</strong>{" "}
                                {previewData.before_summary}
                              </div>
                              <div>
                                <strong className="text-foreground/85">After:</strong>{" "}
                                {previewData.after_summary}
                              </div>
                              <div className="text-foreground/80">
                                Scope: <strong>{previewData.target_scope_label}</strong> ·{" "}
                                {previewData.distinction_note}
                              </div>
                            </div>
                            {(previewData.warnings ?? []).map((w) => (
                              <div
                                key={w}
                                className="text-warning-label flex items-start gap-1.5 pt-0.5 text-[0.7rem]"
                              >
                                <AlertTriangle className="mt-0.5 h-3 w-3 shrink-0" />
                                <span>{w}</span>
                              </div>
                            ))}
                          </>
                        ) : (
                          <>
                            <span className="text-foreground font-medium">
                              {expirationPreview
                                ? `Auto-reverts automatically on ${expirationPreview}`
                                : "Enter a valid duration to calculate auto-revert time."}
                            </span>
                            <span className="text-muted-foreground text-[0.7rem]">
                              {kind === "title_unlock"
                                ? `Title permission only · Does not extend ${terms.schedule_closed.toLowerCase()} or daily watch limits.`
                                : `Account capability override · Does not change ${terms.schedule_closed.toLowerCase()} or daily watch limits.`}
                            </span>
                          </>
                        )}
                      </div>
                    </div>
                  </div>
                </div>
              )}
            </div>

            <WizardFooter
              currentStep={currentStep}
              totalSteps={TIMED_PASS_STEPS.length}
              busy={saving}
              canAdvance={canAdvanceCurrent}
              submitLabel="Grant Timed Pass"
              savingLabel="Granting Pass..."
              onCancel={() => onOpenChange(false)}
              onBack={handleBack}
              onNext={handleNext}
            />
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

function CatalogPoster({
  item,
  failed,
  onError,
}: {
  item: CatalogItem;
  failed: boolean;
  onError: () => void;
}) {
  const posterUrl = !failed ? safeHttpUrl(item.poster_url) : null;
  if (posterUrl) {
    return (
      <img
        src={posterUrl}
        alt=""
        loading="lazy"
        onError={onError}
        className="border-border/70 h-13 w-9 shrink-0 rounded-md border object-cover"
      />
    );
  }
  return (
    <div className="bg-secondary/80 text-muted-foreground border-border/70 flex h-13 w-9 shrink-0 items-center justify-center rounded-md border">
      <Film className="h-4 w-4" />
    </div>
  );
}
