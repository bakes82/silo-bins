import {
  AlertTriangle,
  Bot,
  Boxes,
  Calendar,
  CheckCircle2,
  Film,
  Layers,
  Loader2,
  Plus,
  RotateCcw,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Star,
  Tag,
  UserCircle,
  Users,
  X,
  XCircle,
} from "lucide-react";
import { type RefObject, useEffect, useMemo, useRef, useState } from "react";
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
import { Textarea } from "@/components/ui/textarea";
import { WizardFooter, WizardStepper, type WizardStepDef } from "@/components/ui/wizard";
import { formatProfileOptionLabel, formatProfileShortLabel } from "@/lib/profiles";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  BinMemberProfileOption,
  BinOverview,
  RequestAutoRule,
  RequestAutoRuleAction,
  RequestAutoRuleAnimeFilter,
  RequestAutoRuleInput,
  RequestAutoRuleMediaType,
  RequestAutoRuleScope,
} from "@/types";

interface RequestAutoRuleDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  overview: BinOverview;
  editing: RequestAutoRule | null;
  nextPriority?: number;
  onSaved: () => Promise<void> | void;
}

const AUTO_RULE_STEPS: ReadonlyArray<WizardStepDef> = [
  {
    id: "action-audience",
    title: "Action & Audience",
    subtitle:
      "Choose whether matching requests auto-approve or auto-decline, and who this rule applies to.",
  },
  {
    id: "format-quality",
    title: "Format & Quality",
    subtitle: "Filter by media type, release era, TMDB rating, runtime, or weekly quota.",
  },
  {
    id: "content-people",
    title: "Content, People & Studios",
    subtitle: "Fine-tune by genres, maturity ratings, cast, directors, studios, or keywords.",
  },
  {
    id: "review-save",
    title: "Review & Save",
    subtitle: "Verify your plain-English rule summary before activating it.",
  },
];

const COMMON_GENRES = [
  "Action",
  "Adventure",
  "Animation",
  "Comedy",
  "Crime",
  "Documentary",
  "Drama",
  "Family",
  "Fantasy",
  "Horror",
  "Mystery",
  "Romance",
  "Science Fiction",
  "Thriller",
  "War",
  "Western",
] as const;

const COMMON_CERTIFICATIONS = [
  "G",
  "PG",
  "PG-13",
  "R",
  "NC-17",
  "TV-Y",
  "TV-G",
  "TV-PG",
  "TV-14",
  "TV-MA",
] as const;

const RELEASE_STATUSES = [
  "Released",
  "Returning Series",
  "Ended",
  "In Production",
  "Planned",
] as const;

type PresetId =
  | "block_before_1990"
  | "always_allow_actor"
  | "always_allow_director"
  | "kids_family"
  | "block_low_rated"
  | "block_horror_r"
  | "hold_long_shows";

const QUICK_PRESETS: ReadonlyArray<{
  id: PresetId;
  label: string;
  action: RequestAutoRuleAction;
}> = [
  { id: "block_before_1990", label: "Block Before 1990", action: "decline" },
  { id: "always_allow_actor", label: "Always Allow Actor", action: "approve" },
  { id: "always_allow_director", label: "Always Allow Director", action: "approve" },
  { id: "kids_family", label: "G/PG All-Ages", action: "approve" },
  { id: "block_low_rated", label: "Block Low-Rated (<5.0★)", action: "decline" },
  { id: "block_horror_r", label: "Block Horror / R", action: "decline" },
  { id: "hold_long_shows", label: "Hold Long Shows (8+ Seasons)", action: "decline" },
];

function parseCommaList(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(",")) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const key = trimmed.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(trimmed);
  }
  return out;
}

function toggleStringInList(list: string[], value: string): string[] {
  const lower = value.toLowerCase();
  const exists = list.some((item) => item.toLowerCase() === lower);
  if (exists) {
    return list.filter((item) => item.toLowerCase() !== lower);
  }
  return [...list, value];
}

function removeStringFromList(list: string[], value: string): string[] {
  const lower = value.toLowerCase();
  return list.filter((item) => item.toLowerCase() !== lower);
}

function mergeUniqueStrings(existing: string[], additions: string[]): string[] {
  if (additions.length === 0) return existing;
  const next = [...existing];
  for (const item of additions) {
    if (!next.some((cur) => cur.toLowerCase() === item.toLowerCase())) {
      next.push(item);
    }
  }
  return next;
}

function parseOptionalInt(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const n = Number.parseInt(trimmed, 10);
  return Number.isFinite(n) ? n : undefined;
}

function parseOptionalFloat(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const n = Number.parseFloat(trimmed);
  return Number.isFinite(n) ? n : undefined;
}

function formatRange(
  minVal: number | undefined,
  maxVal: number | undefined,
  unit = "",
  prefix = "",
): string | null {
  const hasMin = minVal != null && minVal > 0;
  const hasMax = maxVal != null && maxVal > 0;
  if (hasMin && hasMax) return `${prefix}${minVal}${unit}–${maxVal}${unit}`;
  if (hasMin) return `${prefix}${minVal}${unit}+`;
  if (hasMax) return `≤ ${prefix}${maxVal}${unit}`;
  return null;
}

interface PillListInputProps {
  id: string;
  label: string;
  placeholder: string;
  helper?: string;
  items: string[];
  draft: string;
  onDraftChange: (next: string) => void;
  onAdd: () => void;
  onRemove: (item: string) => void;
  inputRef?: RefObject<HTMLInputElement | null>;
  tone?: "default" | "exclude";
}

function PillListInput({
  id,
  label,
  placeholder,
  helper,
  items,
  draft,
  onDraftChange,
  onAdd,
  onRemove,
  inputRef,
  tone = "default",
}: PillListInputProps) {
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Label htmlFor={id}>{label}</Label>
        {items.length > 0 && (
          <Badge
            variant={tone === "exclude" ? "dangerSoft" : "secondary"}
            className="tabular-nums"
          >
            {items.length} added
          </Badge>
        )}
      </div>
      <div className="flex items-center gap-2">
        <Input
          ref={inputRef}
          id={id}
          value={draft}
          onChange={(e) => onDraftChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              onAdd();
            }
          }}
          placeholder={placeholder}
          className="flex-1"
        />
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={!draft.trim()}
          onClick={onAdd}
        >
          <Plus className="h-3.5 w-3.5" />
          Add
        </Button>
      </div>
      {items.length > 0 && (
        <div className="flex flex-wrap gap-1.5 pt-0.5">
          {items.map((item) => (
            <span
              key={item}
              className={cn(
                "inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[0.72rem] font-medium",
                tone === "exclude"
                  ? "border-destructive/30 bg-destructive/10 text-destructive-label"
                  : "border-primary/30 bg-primary/10 text-primary",
              )}
            >
              <span>{item}</span>
              <button
                type="button"
                aria-label={`Remove ${item}`}
                onClick={() => onRemove(item)}
                className="rounded-xs opacity-75 transition-opacity hover:opacity-100"
              >
                <X className="h-3 w-3" />
              </button>
            </span>
          ))}
        </div>
      )}
      {helper && <p className="text-muted-foreground text-[0.7rem]">{helper}</p>}
    </div>
  );
}

export function RequestAutoRuleDialog({
  open,
  onOpenChange,
  overview,
  editing,
  nextPriority = 1,
  onSaved,
}: RequestAutoRuleDialogProps) {
  const { terms } = useTerms();
  const isEdit = Boolean(editing);
  const { bin, parent_group: parentGroup } = overview;
  const subGroups = useMemo(() => overview.sub_groups ?? [], [overview.sub_groups]);
  const allTargetGroups = useMemo(() => [parentGroup, ...subGroups], [parentGroup, subGroups]);
  const members = useMemo(() => overview.members ?? [], [overview.members]);

  const prevOpenRef = useRef(false);
  const prevEditIdRef = useRef<string | null>(null);
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const actorsInputRef = useRef<HTMLInputElement | null>(null);
  const directorsInputRef = useRef<HTMLInputElement | null>(null);

  // Wizard progression
  const [currentStep, setCurrentStep] = useState(0);
  const [maxReachedStep, setMaxReachedStep] = useState(0);
  const [activePresetId, setActivePresetId] = useState<PresetId | null>(null);
  const [pendingStep3Focus, setPendingStep3Focus] = useState<"actors" | "directors" | null>(null);

  // Step 1: Action & Audience
  const [name, setName] = useState("");
  const [priority, setPriority] = useState("1");
  const [action, setAction] = useState<RequestAutoRuleAction>("approve");
  const [declineReason, setDeclineReason] = useState("");
  const [scopeKind, setScopeKind] = useState<RequestAutoRuleScope>("bin");
  const [targetGroupId, setTargetGroupId] = useState(parentGroup.id);
  const [selectedUserIds, setSelectedUserIds] = useState<string[]>([]);
  const [pickUserId, setPickUserId] = useState("");
  const [selectedProfileKeys, setSelectedProfileKeys] = useState<string[]>([]);
  const [pickProfileKey, setPickProfileKey] = useState("");
  const [binProfiles, setBinProfiles] = useState<BinMemberProfileOption[]>([]);
  const [profilesLoading, setProfilesLoading] = useState(false);
  const [profilesLoadedForBinId, setProfilesLoadedForBinId] = useState<string | null>(null);
  const [profilesError, setProfilesError] = useState<string | null>(null);
  const [profilesRetryTick, setProfilesRetryTick] = useState(0);
  const [enabled, setEnabled] = useState(true);

  // Step 2: Format & Quality
  const [mediaType, setMediaType] = useState<RequestAutoRuleMediaType>("any");
  const [animeFilter, setAnimeFilter] = useState<RequestAutoRuleAnimeFilter>("any");
  const [maxPerWeek, setMaxPerWeek] = useState("5");
  const [minYear, setMinYear] = useState("");
  const [maxYear, setMaxYear] = useState("");
  const [minRating, setMinRating] = useState("");
  const [maxRating, setMaxRating] = useState("");
  const [minVoteCount, setMinVoteCount] = useState("");
  const [minRuntime, setMinRuntime] = useState("");
  const [maxRuntime, setMaxRuntime] = useState("");
  const [minSeasons, setMinSeasons] = useState("");
  const [maxSeasons, setMaxSeasons] = useState("");
  const [releaseStatuses, setReleaseStatuses] = useState<string[]>([]);

  // Step 3: Content, People & Studios
  const [includeGenres, setIncludeGenres] = useState<string[]>([]);
  const [excludeGenres, setExcludeGenres] = useState<string[]>([]);
  const [customIncludeGenre, setCustomIncludeGenre] = useState("");
  const [customExcludeGenre, setCustomExcludeGenre] = useState("");
  const [includeCerts, setIncludeCerts] = useState<string[]>([]);
  const [excludeCerts, setExcludeCerts] = useState<string[]>([]);
  const [actors, setActors] = useState<string[]>([]);
  const [actorDraft, setActorDraft] = useState("");
  const [directors, setDirectors] = useState<string[]>([]);
  const [directorDraft, setDirectorDraft] = useState("");
  const [studios, setStudios] = useState<string[]>([]);
  const [studioDraft, setStudioDraft] = useState("");
  const [includeKeywords, setIncludeKeywords] = useState<string[]>([]);
  const [includeKeywordDraft, setIncludeKeywordDraft] = useState("");
  const [excludeKeywords, setExcludeKeywords] = useState<string[]>([]);
  const [excludeKeywordDraft, setExcludeKeywordDraft] = useState("");

  const [saving, setSaving] = useState(false);

  function resetMetadataFields() {
    setAnimeFilter("any");
    setMinYear("");
    setMaxYear("");
    setMinRating("");
    setMaxRating("");
    setMinVoteCount("");
    setMinRuntime("");
    setMaxRuntime("");
    setMinSeasons("");
    setMaxSeasons("");
    setReleaseStatuses([]);
    setIncludeGenres([]);
    setExcludeGenres([]);
    setCustomIncludeGenre("");
    setCustomExcludeGenre("");
    setIncludeCerts([]);
    setExcludeCerts([]);
    setActors([]);
    setActorDraft("");
    setDirectors([]);
    setDirectorDraft("");
    setStudios([]);
    setStudioDraft("");
    setIncludeKeywords([]);
    setIncludeKeywordDraft("");
    setExcludeKeywords([]);
    setExcludeKeywordDraft("");
    setActivePresetId(null);
    setPendingStep3Focus(null);
  }

  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    const prevEditId = prevEditIdRef.current;
    const currentEditId = editing?.id ?? null;
    prevOpenRef.current = open;
    prevEditIdRef.current = open ? currentEditId : null;

    if (!open) return;
    if (wasOpen && prevEditId === currentEditId) return;

    setCurrentStep(0);
    setMaxReachedStep(0);
    setActivePresetId(null);
    setPendingStep3Focus(null);

    if (editing) {
      setName(editing.name);
      setPriority(String(editing.priority ?? 1));
      setAction(editing.action);
      setScopeKind(editing.scope_kind);
      setTargetGroupId(
        editing.target_group_id ? String(editing.target_group_id) : parentGroup.id,
      );
      const initialUsers =
        editing.target_user_ids && editing.target_user_ids.length > 0
          ? editing.target_user_ids.map(String)
          : editing.target_user_id
            ? [String(editing.target_user_id)]
            : [];
      setSelectedUserIds(Array.from(new Set(initialUsers)));
      setPickUserId("");
      setSelectedProfileKeys(Array.from(new Set(editing.target_profile_keys ?? [])));
      setPickProfileKey("");
      setMediaType(editing.media_type || "any");
      setAnimeFilter(editing.anime_filter || "any");
      setEnabled(editing.enabled);

      setMinYear(editing.min_year ? String(editing.min_year) : "");
      setMaxYear(editing.max_year ? String(editing.max_year) : "");
      setMinRating(
        editing.min_rating != null && editing.min_rating > 0 ? String(editing.min_rating) : "",
      );
      setMaxRating(
        editing.max_rating != null && editing.max_rating > 0 ? String(editing.max_rating) : "",
      );
      setMinVoteCount(editing.min_vote_count ? String(editing.min_vote_count) : "");
      setMinRuntime(editing.min_runtime_minutes ? String(editing.min_runtime_minutes) : "");
      setMaxRuntime(editing.max_runtime_minutes ? String(editing.max_runtime_minutes) : "");
      setMinSeasons(editing.min_seasons ? String(editing.min_seasons) : "");
      setMaxSeasons(editing.max_seasons ? String(editing.max_seasons) : "");
      setReleaseStatuses([...(editing.release_statuses ?? [])]);

      setIncludeGenres([...(editing.include_genres ?? [])]);
      setExcludeGenres([...(editing.exclude_genres ?? [])]);
      setCustomIncludeGenre("");
      setCustomExcludeGenre("");
      setIncludeCerts([...(editing.include_certifications ?? [])]);
      setExcludeCerts([...(editing.exclude_certifications ?? [])]);

      setActors([...(editing.include_actors ?? [])]);
      setActorDraft("");
      setDirectors([...(editing.include_directors ?? [])]);
      setDirectorDraft("");
      setStudios([...(editing.include_studios ?? [])]);
      setStudioDraft("");
      setIncludeKeywords([...(editing.include_keywords ?? [])]);
      setIncludeKeywordDraft("");
      setExcludeKeywords([...(editing.exclude_keywords ?? [])]);
      setExcludeKeywordDraft("");

      setMaxPerWeek(String(editing.max_per_week ?? 0));
      setDeclineReason(editing.decline_reason ?? "");
    } else {
      setName("");
      setPriority(String(Math.max(1, nextPriority)));
      setAction("approve");
      setScopeKind("bin");
      setTargetGroupId(parentGroup.id);
      setSelectedUserIds([]);
      setPickUserId("");
      setSelectedProfileKeys([]);
      setPickProfileKey("");
      setMediaType("any");
      setEnabled(true);
      resetMetadataFields();
      setMaxPerWeek("5");
      setDeclineReason("");
    }
  }, [open, editing, nextPriority, parentGroup, subGroups, members]);

  // Reset scroll on step change and honor pending actor/director focus when entering Step 3
  useEffect(() => {
    if (!open) return;
    if (currentStep === 2 && pendingStep3Focus) {
      const target = pendingStep3Focus;
      setPendingStep3Focus(null);
      requestAnimationFrame(() => {
        const ref = target === "actors" ? actorsInputRef.current : directorsInputRef.current;
        ref?.scrollIntoView({ behavior: "smooth", block: "center" });
        ref?.focus();
      });
      return;
    }
    bodyRef.current?.scrollTo({ top: 0, behavior: "auto" });
  }, [currentStep, open, pendingStep3Focus]);

  function applyPreset(presetId: PresetId) {
    resetMetadataFields();
    setMediaType("any");
    setEnabled(true);
    setActivePresetId(presetId);

    switch (presetId) {
      case "block_before_1990":
        setName("Block Before 1990");
        setAction("decline");
        setMaxYear("1989");
        setDeclineReason(
          "Requests for titles released before 1990 require manual manager approval.",
        );
        break;
      case "always_allow_actor":
        setName("Always Allow Favorite Actor");
        setAction("approve");
        setMaxPerWeek("0");
        setDeclineReason("");
        setPendingStep3Focus("actors");
        break;
      case "always_allow_director":
        setName("Always Allow Favorite Director");
        setAction("approve");
        setMaxPerWeek("0");
        setDeclineReason("");
        setPendingStep3Focus("directors");
        break;
      case "kids_family":
        setName("G/PG All-Ages");
        setAction("approve");
        setIncludeCerts(["G", "PG"]);
        setIncludeGenres(["Animation", "Family"]);
        setMaxPerWeek("3");
        setDeclineReason("");
        break;
      case "block_low_rated":
        setName("Block Low-Rated (<5.0★)");
        setAction("decline");
        setMaxRating("5.0");
        setDeclineReason("Titles rated 5.0★ or below on TMDB require manual review.");
        break;
      case "block_horror_r":
        setName("Block Horror / R");
        setAction("decline");
        setIncludeGenres(["Horror"]);
        setIncludeCerts(["R", "NC-17", "TV-MA"]);
        setDeclineReason("Horror and R / TV-MA titles are restricted by Bin auto-moderation.");
        break;
      case "hold_long_shows":
        setName("Hold Long Shows (8+ Seasons)");
        setAction("decline");
        setMediaType("series");
        setMinSeasons("8");
        setDeclineReason(
          "Long-running series (8+ seasons) require manager approval to manage storage.",
        );
        break;
    }
  }

  function handleToggleIncludeGenre(genre: string) {
    setIncludeGenres((prev) => toggleStringInList(prev, genre));
    setExcludeGenres((prev) => removeStringFromList(prev, genre));
  }

  function handleToggleExcludeGenre(genre: string) {
    setExcludeGenres((prev) => toggleStringInList(prev, genre));
    setIncludeGenres((prev) => removeStringFromList(prev, genre));
  }

  function handleAddCustomGenre(target: "include" | "exclude") {
    const raw = target === "include" ? customIncludeGenre : customExcludeGenre;
    const items = parseCommaList(raw);
    if (items.length === 0) return;
    if (target === "include") {
      setIncludeGenres((prev) => mergeUniqueStrings(prev, items));
      setExcludeGenres((prev) =>
        prev.filter((g) => !items.some((item) => item.toLowerCase() === g.toLowerCase())),
      );
      setCustomIncludeGenre("");
    } else {
      setExcludeGenres((prev) => mergeUniqueStrings(prev, items));
      setIncludeGenres((prev) =>
        prev.filter((g) => !items.some((item) => item.toLowerCase() === g.toLowerCase())),
      );
      setCustomExcludeGenre("");
    }
  }

  function handleToggleIncludeCert(cert: string) {
    setIncludeCerts((prev) => toggleStringInList(prev, cert));
    setExcludeCerts((prev) => removeStringFromList(prev, cert));
  }

  function handleToggleExcludeCert(cert: string) {
    setExcludeCerts((prev) => toggleStringInList(prev, cert));
    setIncludeCerts((prev) => removeStringFromList(prev, cert));
  }

  function handleToggleReleaseStatus(status: string, checked: boolean) {
    setReleaseStatuses((prev) => {
      const lower = status.toLowerCase();
      const exists = prev.some((s) => s.toLowerCase() === lower);
      if (checked) {
        return exists ? prev : [...prev, status];
      }
      return prev.filter((s) => s.toLowerCase() !== lower);
    });
  }

  const remainingMembers = useMemo(
    () => members.filter((m) => !selectedUserIds.includes(m.id)),
    [members, selectedUserIds],
  );

  const memberById = useMemo(() => {
    const map = new Map<string, (typeof members)[number]>();
    for (const m of members) map.set(m.id, m);
    return map;
  }, [members]);

  useEffect(() => {
    if (pickUserId && !remainingMembers.some((m) => m.id === pickUserId)) {
      setPickUserId("");
    }
  }, [pickUserId, remainingMembers]);

  useEffect(() => {
    if (!open) {
      setProfilesLoadedForBinId(null);
      setProfilesError(null);
      return;
    }
    if (scopeKind !== "profile") return;
    if (profilesLoadedForBinId === bin.id) return;

    let cancelled = false;
    if (profilesLoadedForBinId && profilesLoadedForBinId !== bin.id) {
      setBinProfiles([]);
    }
    setProfilesLoading(true);
    setProfilesError(null);
    api
      .listBinMemberProfiles(bin.id)
      .then((items) => {
        if (cancelled) return;
        setBinProfiles(items);
        setProfilesLoadedForBinId(bin.id);
      })
      .catch((err) => {
        if (cancelled) return;
        setProfilesError(getErrorMessage(err, "Failed to load Bin member profiles."));
      })
      .finally(() => {
        if (!cancelled) setProfilesLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [open, scopeKind, bin.id, profilesLoadedForBinId, profilesRetryTick]);

  const remainingProfiles = useMemo(
    () => binProfiles.filter((p) => !selectedProfileKeys.includes(p.key)),
    [binProfiles, selectedProfileKeys],
  );

  const profileByKey = useMemo(() => {
    const map = new Map<string, BinMemberProfileOption>();
    for (const p of binProfiles) map.set(p.key, p);
    return map;
  }, [binProfiles]);

  useEffect(() => {
    if (pickProfileKey && !remainingProfiles.some((p) => p.key === pickProfileKey)) {
      setPickProfileKey("");
    }
  }, [pickProfileKey, remainingProfiles]);

  function addProfileByKey(pkey: string) {
    if (!pkey) return;
    setSelectedProfileKeys((prev) => (prev.includes(pkey) ? prev : [...prev, pkey]));
    setPickProfileKey((cur) => (cur === pkey ? "" : cur));
  }

  function removeProfileByKey(pkey: string) {
    setSelectedProfileKeys((prev) => prev.filter((k) => k !== pkey));
  }

  function addUserById(uid: string) {
    if (!uid) return;
    setSelectedUserIds((prev) => (prev.includes(uid) ? prev : [...prev, uid]));
    setPickUserId((cur) => (cur === uid ? "" : cur));
  }

  function removeUserById(uid: string) {
    setSelectedUserIds((prev) => prev.filter((id) => id !== uid));
  }

  function handleAddPill(
    draft: string,
    setItems: React.Dispatch<React.SetStateAction<string[]>>,
    setDraft: React.Dispatch<React.SetStateAction<string>>,
  ) {
    const parsed = parseCommaList(draft);
    if (parsed.length === 0) return;
    setItems((prev) => mergeUniqueStrings(prev, parsed));
    setDraft("");
  }

  // Flush any pending dropdown target picks on Step 1
  function flushStep1Drafts(): { userIds: string[]; profileKeys: string[] } {
    let nextUsers = [...selectedUserIds];
    if (
      scopeKind === "user" &&
      pickUserId &&
      members.some((m) => m.id === pickUserId) &&
      !nextUsers.includes(pickUserId)
    ) {
      nextUsers = [...nextUsers, pickUserId];
      setSelectedUserIds(nextUsers);
      setPickUserId("");
    }
    let nextProfiles = [...selectedProfileKeys];
    if (scopeKind === "profile" && pickProfileKey && !nextProfiles.includes(pickProfileKey)) {
      nextProfiles = [...nextProfiles, pickProfileKey];
      setSelectedProfileKeys(nextProfiles);
      setPickProfileKey("");
    }
    return { userIds: nextUsers, profileKeys: nextProfiles };
  }

  // Flush uncommitted custom genres and all 5 Step 3 pill inputs so nothing typed is lost
  function flushStep3Drafts() {
    const pendingIncGenres = parseCommaList(customIncludeGenre);
    const pendingExcGenres = parseCommaList(customExcludeGenre);
    let finalIncludeGenres = [...includeGenres];
    let finalExcludeGenres = [...excludeGenres];

    if (pendingIncGenres.length > 0) {
      finalIncludeGenres = mergeUniqueStrings(finalIncludeGenres, pendingIncGenres);
      finalExcludeGenres = finalExcludeGenres.filter(
        (g) => !pendingIncGenres.some((item) => item.toLowerCase() === g.toLowerCase()),
      );
    }
    if (pendingExcGenres.length > 0) {
      finalExcludeGenres = mergeUniqueStrings(finalExcludeGenres, pendingExcGenres);
      finalIncludeGenres = finalIncludeGenres.filter(
        (g) => !pendingExcGenres.some((item) => item.toLowerCase() === g.toLowerCase()),
      );
    }
    if (pendingIncGenres.length > 0 || pendingExcGenres.length > 0) {
      setIncludeGenres(finalIncludeGenres);
      setExcludeGenres(finalExcludeGenres);
      setCustomIncludeGenre("");
      setCustomExcludeGenre("");
    }

    const finalActors = mergeUniqueStrings(actors, parseCommaList(actorDraft));
    const finalDirectors = mergeUniqueStrings(directors, parseCommaList(directorDraft));
    const finalStudios = mergeUniqueStrings(studios, parseCommaList(studioDraft));
    const finalIncludeKeywords = mergeUniqueStrings(
      includeKeywords,
      parseCommaList(includeKeywordDraft),
    );
    const finalExcludeKeywords = mergeUniqueStrings(
      excludeKeywords,
      parseCommaList(excludeKeywordDraft),
    );

    if (actorDraft.trim()) {
      setActors(finalActors);
      setActorDraft("");
    }
    if (directorDraft.trim()) {
      setDirectors(finalDirectors);
      setDirectorDraft("");
    }
    if (studioDraft.trim()) {
      setStudios(finalStudios);
      setStudioDraft("");
    }
    if (includeKeywordDraft.trim()) {
      setIncludeKeywords(finalIncludeKeywords);
      setIncludeKeywordDraft("");
    }
    if (excludeKeywordDraft.trim()) {
      setExcludeKeywords(finalExcludeKeywords);
      setExcludeKeywordDraft("");
    }

    return {
      finalIncludeGenres,
      finalExcludeGenres,
      finalActors,
      finalDirectors,
      finalStudios,
      finalIncludeKeywords,
      finalExcludeKeywords,
    };
  }

  // Per-step validation
  const step1Error = useMemo(() => {
    if (!name.trim()) return "Enter a name for this auto-moderation rule.";
    if (scopeKind === "sub_group") {
      if (!targetGroupId || !allTargetGroups.some((g) => g.id === targetGroupId)) {
        return `Select a valid target ${terms.subgroup_singular} or Main ${terms.group_singular}.`;
      }
    }
    if (scopeKind === "user") {
      const effectiveUsers = new Set(selectedUserIds);
      if (pickUserId && members.some((m) => m.id === pickUserId)) {
        effectiveUsers.add(pickUserId);
      }
      const validCount = Array.from(effectiveUsers).filter((uid) =>
        members.some((m) => m.id === uid),
      ).length;
      if (validCount === 0) return `Select at least one ${terms.group_singular} member.`;
    }
    if (scopeKind === "profile") {
      const effectiveProfiles = new Set(selectedProfileKeys);
      if (pickProfileKey) effectiveProfiles.add(pickProfileKey);
      let validList = Array.from(effectiveProfiles);
      if (profilesLoadedForBinId === bin.id && binProfiles.length > 0) {
        const validKeys = new Set(binProfiles.map((p) => p.key));
        validList = validList.filter((k) => validKeys.has(k));
      }
      if (validList.length === 0) return `Select at least one ${terms.group_singular} member profile.`;
    }
    return null;
  }, [
    name,
    scopeKind,
    targetGroupId,
    allTargetGroups,
    selectedUserIds,
    pickUserId,
    members,
    selectedProfileKeys,
    pickProfileKey,
    profilesLoadedForBinId,
    bin.id,
    binProfiles,
    terms.group_singular,
    terms.subgroup_singular,
  ]);

  const step2Error = useMemo(() => {
    const pMinYear = parseOptionalInt(minYear);
    const pMaxYear = parseOptionalInt(maxYear);
    if (pMinYear != null && pMaxYear != null && pMinYear > pMaxYear) {
      return "Min Year cannot be greater than Max Year.";
    }

    const pMinRating = parseOptionalFloat(minRating);
    const pMaxRating = parseOptionalFloat(maxRating);
    if (pMinRating != null && (pMinRating < 0.1 || pMinRating > 10)) {
      return "Min TMDB Rating must be between 0.1 and 10.";
    }
    if (pMaxRating != null && (pMaxRating < 0.1 || pMaxRating > 10)) {
      return "Max TMDB Rating must be between 0.1 and 10.";
    }
    if (pMinRating != null && pMaxRating != null && pMinRating > pMaxRating) {
      return "Min TMDB Rating cannot be greater than Max TMDB Rating.";
    }

    const pMinRuntime = parseOptionalInt(minRuntime);
    const pMaxRuntime = parseOptionalInt(maxRuntime);
    if (pMinRuntime != null && pMaxRuntime != null && pMinRuntime > pMaxRuntime) {
      return "Min Runtime cannot be greater than Max Runtime.";
    }

    if (mediaType !== "movie") {
      const pMinSeasons = parseOptionalInt(minSeasons);
      const pMaxSeasons = parseOptionalInt(maxSeasons);
      if (pMinSeasons != null && pMaxSeasons != null && pMinSeasons > pMaxSeasons) {
        return "Min Seasons cannot be greater than Max Seasons.";
      }
    }
    return null;
  }, [
    minYear,
    maxYear,
    minRating,
    maxRating,
    minRuntime,
    maxRuntime,
    mediaType,
    minSeasons,
    maxSeasons,
  ]);

  const canAdvanceCurrentStep = useMemo(() => {
    if (currentStep === 0) return step1Error === null;
    if (currentStep === 1) return step2Error === null;
    if (currentStep === 2) return true;
    return step1Error === null && step2Error === null;
  }, [currentStep, step1Error, step2Error]);

  function handleNext() {
    if (currentStep === 0) {
      flushStep1Drafts();
      if (step1Error) {
        toast.error(step1Error);
        return;
      }
    }
    if (currentStep === 1 && step2Error) {
      toast.error(step2Error);
      return;
    }
    if (currentStep === 2) {
      flushStep3Drafts();
    }
    const nextStep = Math.min(AUTO_RULE_STEPS.length - 1, currentStep + 1);
    setCurrentStep(nextStep);
    setMaxReachedStep((prev) => Math.max(prev, nextStep));
  }

  function handleBack() {
    if (currentStep === 2) {
      flushStep3Drafts();
    }
    setCurrentStep((prev) => Math.max(0, prev - 1));
  }

  function handleSelectStep(idx: number) {
    if (idx === currentStep) return;
    if (currentStep === 0) {
      flushStep1Drafts();
    }
    if (currentStep === 2) {
      flushStep3Drafts();
    }
    if (!isEdit && idx > currentStep) {
      if (currentStep === 0 && step1Error) {
        toast.error(step1Error);
        return;
      }
      if (currentStep === 1 && step2Error) {
        toast.error(step2Error);
        return;
      }
    }
    setCurrentStep(idx);
    setMaxReachedStep((prev) => Math.max(prev, idx));
  }

  // Live Review Summary computations for Step 4
  const reviewSummary = useMemo(() => {
    const pMinYear = parseOptionalInt(minYear);
    const pMaxYear = parseOptionalInt(maxYear);
    const pMinRating = parseOptionalFloat(minRating);
    const pMaxRating = parseOptionalFloat(maxRating);
    const pMinVoteCount = parseOptionalInt(minVoteCount);
    const pMinRuntime = parseOptionalInt(minRuntime);
    const pMaxRuntime = parseOptionalInt(maxRuntime);
    const pMinSeasons = mediaType !== "movie" ? parseOptionalInt(minSeasons) : undefined;
    const pMaxSeasons = mediaType !== "movie" ? parseOptionalInt(maxSeasons) : undefined;
    const parsedCap = Math.max(0, Number.parseInt(maxPerWeek, 10) || 0);
    const parsedPriority = Math.max(0, Number.parseInt(priority, 10) || 0);

    // Audience label
    let audienceLabel = `Whole ${terms.group_singular} (${bin.name})`;
    if (scopeKind === "sub_group") {
      if (targetGroupId === parentGroup.id) {
        audienceLabel = `${parentGroup.name} (Main ${terms.group_singular} — direct members)`;
      } else {
        const sg = subGroups.find((g) => g.id === targetGroupId);
        audienceLabel = sg
          ? `${terms.subgroup_singular}: ${sg.name}`
          : `${terms.subgroup_singular} #${targetGroupId}`;
      }
    } else if (scopeKind === "user") {
      const names = selectedUserIds.map((uid) => memberById.get(uid)?.username || `User #${uid}`);
      audienceLabel =
        names.length > 0 ? `Members: ${names.join(", ")}` : "No members selected";
    } else if (scopeKind === "profile") {
      const labels = selectedProfileKeys.map((pkey) => {
        const prof = profileByKey.get(pkey);
        return prof ? formatProfileShortLabel(prof) : pkey;
      });
      audienceLabel =
        labels.length > 0 ? `Profiles: ${labels.join(", ")}` : "No profiles selected";
    }

    const mediaLabel =
      mediaType === "movie"
        ? "Movies only"
        : mediaType === "series"
          ? "TV Series only"
          : "Movies & TV Series";

    const animeLabel =
      animeFilter === "only_anime"
        ? "Anime only"
        : animeFilter === "exclude_anime"
          ? "Exclude anime"
          : null;

    const yearText = formatRange(pMinYear, pMaxYear);
    const ratingText = formatRange(pMinRating, pMaxRating, "★");
    const runtimeText = formatRange(pMinRuntime, pMaxRuntime, " min");
    const seasonsText = formatRange(pMinSeasons, pMaxSeasons, " seasons");

    const effectiveIncGenres = mergeUniqueStrings(includeGenres, parseCommaList(customIncludeGenre));
    const effectiveExcGenres = mergeUniqueStrings(excludeGenres, parseCommaList(customExcludeGenre));
    const effectiveActors = mergeUniqueStrings(actors, parseCommaList(actorDraft));
    const effectiveDirectors = mergeUniqueStrings(directors, parseCommaList(directorDraft));
    const effectiveStudios = mergeUniqueStrings(studios, parseCommaList(studioDraft));
    const effectiveIncKeywords = mergeUniqueStrings(
      includeKeywords,
      parseCommaList(includeKeywordDraft),
    );
    const effectiveExcKeywords = mergeUniqueStrings(
      excludeKeywords,
      parseCommaList(excludeKeywordDraft),
    );

    const conditionClauses: string[] = [];
    if (animeLabel) conditionClauses.push(animeLabel.toLowerCase());
    if (yearText) conditionClauses.push(`released ${yearText}`);
    if (ratingText) conditionClauses.push(`rated ${ratingText} on TMDB`);
    if (pMinVoteCount && pMinVoteCount > 0) conditionClauses.push(`at least ${pMinVoteCount} TMDB votes`);
    if (runtimeText) conditionClauses.push(`runtime ${runtimeText}`);
    if (seasonsText) conditionClauses.push(`with ${seasonsText}`);
    if (releaseStatuses.length > 0) {
      conditionClauses.push(`status is ${releaseStatuses.join(" / ")}`);
    }
    if (effectiveIncGenres.length > 0) {
      conditionClauses.push(`genre matches ${effectiveIncGenres.join(", ")}`);
    }
    if (effectiveExcGenres.length > 0) {
      conditionClauses.push(`excluding genres ${effectiveExcGenres.join(", ")}`);
    }
    if (includeCerts.length > 0) {
      conditionClauses.push(`certified ${includeCerts.join(", ")}`);
    }
    if (excludeCerts.length > 0) {
      conditionClauses.push(`excluding certifications ${excludeCerts.join(", ")}`);
    }
    if (effectiveActors.length > 0) {
      conditionClauses.push(`featuring ${effectiveActors.join(", ")}`);
    }
    if (effectiveDirectors.length > 0) {
      conditionClauses.push(`directed/created by ${effectiveDirectors.join(", ")}`);
    }
    if (effectiveStudios.length > 0) {
      conditionClauses.push(`from studio/network ${effectiveStudios.join(", ")}`);
    }
    if (effectiveIncKeywords.length > 0) {
      conditionClauses.push(`matching keywords ${effectiveIncKeywords.join(", ")}`);
    }
    if (effectiveExcKeywords.length > 0) {
      conditionClauses.push(`excluding keywords ${effectiveExcKeywords.join(", ")}`);
    }

    const isCatchAll = mediaType === "any" && conditionClauses.length === 0;

    const verb = action === "approve" ? "Automatically approve" : "Automatically decline";
    const subject = mediaType === "any" ? "any request" : `${mediaLabel.toLowerCase()} requests`;
    const whereClause =
      conditionClauses.length > 0 ? ` when ${conditionClauses.join("; ")}` : "";
    const quotaClause =
      action === "approve"
        ? parsedCap > 0
          ? ` (up to ${parsedCap}/week per member)`
          : " (no weekly cap)"
        : "";

    const sentence = `${verb} ${subject} from ${audienceLabel}${whereClause}${quotaClause}.`;

    return {
      audienceLabel,
      mediaLabel,
      animeLabel,
      yearText,
      ratingText,
      minVotes: pMinVoteCount && pMinVoteCount > 0 ? pMinVoteCount : null,
      runtimeText,
      seasonsText,
      parsedCap,
      parsedPriority,
      effectiveIncGenres,
      effectiveExcGenres,
      effectiveActors,
      effectiveDirectors,
      effectiveStudios,
      effectiveIncKeywords,
      effectiveExcKeywords,
      isCatchAll,
      sentence,
    };
  }, [
    minYear,
    maxYear,
    minRating,
    maxRating,
    minVoteCount,
    minRuntime,
    maxRuntime,
    minSeasons,
    maxSeasons,
    mediaType,
    animeFilter,
    maxPerWeek,
    priority,
    bin.name,
    scopeKind,
    targetGroupId,
    parentGroup,
    subGroups,
    selectedUserIds,
    memberById,
    selectedProfileKeys,
    profileByKey,
    releaseStatuses,
    includeGenres,
    excludeGenres,
    customIncludeGenre,
    customExcludeGenre,
    includeCerts,
    excludeCerts,
    actors,
    actorDraft,
    directors,
    directorDraft,
    studios,
    studioDraft,
    includeKeywords,
    includeKeywordDraft,
    excludeKeywords,
    excludeKeywordDraft,
    action,
    terms.group_singular,
    terms.subgroup_singular,
  ]);

  async function submitRule() {
    const { userIds: flushedUsers, profileKeys: flushedProfiles } = flushStep1Drafts();

    const cleanName = name.trim();
    if (!cleanName) {
      setCurrentStep(0);
      toast.error("Enter a name for this auto-moderation rule.");
      return;
    }

    if (scopeKind === "sub_group") {
      if (!targetGroupId || !allTargetGroups.some((g) => g.id === targetGroupId)) {
        setCurrentStep(0);
        toast.error(
          `Select a valid target ${terms.subgroup_singular} or Main ${terms.group_singular}.`,
        );
        return;
      }
    }

    let finalUserIds = flushedUsers;
    if (scopeKind === "user") {
      finalUserIds = finalUserIds.filter((uid) => members.some((m) => m.id === uid));
      if (finalUserIds.length === 0) {
        setCurrentStep(0);
        toast.error("Select at least one valid Bin member.");
        return;
      }
    }

    let finalProfileKeys = flushedProfiles;
    if (scopeKind === "profile") {
      if (profilesLoadedForBinId === bin.id && binProfiles.length > 0) {
        const validKeys = new Set(binProfiles.map((p) => p.key));
        finalProfileKeys = finalProfileKeys.filter((k) => validKeys.has(k));
      }
      if (finalProfileKeys.length === 0) {
        setCurrentStep(0);
        toast.error("Select at least one Bin member profile.");
        return;
      }
    }

    if (step2Error) {
      setCurrentStep(1);
      toast.error(step2Error);
      return;
    }

    const {
      finalIncludeGenres,
      finalExcludeGenres,
      finalActors,
      finalDirectors,
      finalStudios,
      finalIncludeKeywords,
      finalExcludeKeywords,
    } = flushStep3Drafts();

    const parsedPriority = Math.max(0, Number.parseInt(priority, 10) || 0);
    const parsedCap = Math.max(0, Number.parseInt(maxPerWeek, 10) || 0);

    const pMinYear = parseOptionalInt(minYear);
    const pMaxYear = parseOptionalInt(maxYear);
    const pMinRating = parseOptionalFloat(minRating);
    const pMaxRating = parseOptionalFloat(maxRating);
    const pMinVoteCount = parseOptionalInt(minVoteCount);
    const pMinRuntime = parseOptionalInt(minRuntime);
    const pMaxRuntime = parseOptionalInt(maxRuntime);
    const pMinSeasons = mediaType !== "movie" ? parseOptionalInt(minSeasons) : undefined;
    const pMaxSeasons = mediaType !== "movie" ? parseOptionalInt(maxSeasons) : undefined;

    const numericUserIds = finalUserIds.map(Number);

    const payload: RequestAutoRuleInput = {
      name: cleanName,
      enabled,
      priority: parsedPriority,
      action,
      scope_kind: scopeKind,
      ...(scopeKind === "sub_group" ? { target_group_id: Number(targetGroupId) } : {}),
      ...(scopeKind === "user"
        ? {
            target_user_ids: numericUserIds,
            ...(numericUserIds.length === 1 ? { target_user_id: numericUserIds[0] } : {}),
          }
        : {}),
      ...(scopeKind === "profile" ? { target_profile_keys: finalProfileKeys } : {}),
      media_type: mediaType,
      anime_filter: animeFilter,
      max_per_week: action === "approve" ? parsedCap : 0,
      decline_reason: action === "decline" ? declineReason.trim() : "",
      ...(pMinYear != null && pMinYear > 0 ? { min_year: pMinYear } : {}),
      ...(pMaxYear != null && pMaxYear > 0 ? { max_year: pMaxYear } : {}),
      ...(pMinRating != null && pMinRating > 0 ? { min_rating: pMinRating } : {}),
      ...(pMaxRating != null && pMaxRating > 0 ? { max_rating: pMaxRating } : {}),
      ...(pMinVoteCount != null && pMinVoteCount > 0 ? { min_vote_count: pMinVoteCount } : {}),
      ...(pMinRuntime != null && pMinRuntime > 0 ? { min_runtime_minutes: pMinRuntime } : {}),
      ...(pMaxRuntime != null && pMaxRuntime > 0 ? { max_runtime_minutes: pMaxRuntime } : {}),
      ...(pMinSeasons != null && pMinSeasons > 0 ? { min_seasons: pMinSeasons } : {}),
      ...(pMaxSeasons != null && pMaxSeasons > 0 ? { max_seasons: pMaxSeasons } : {}),
      include_genres: finalIncludeGenres,
      exclude_genres: finalExcludeGenres,
      include_certifications: includeCerts,
      exclude_certifications: excludeCerts,
      include_actors: finalActors,
      include_directors: finalDirectors,
      include_studios: finalStudios,
      include_keywords: finalIncludeKeywords,
      exclude_keywords: finalExcludeKeywords,
      release_statuses: releaseStatuses,
    };

    setSaving(true);
    try {
      if (editing) {
        await api.updateRequestAutoRule(bin.id, editing.id, payload);
        toast.success(`Updated auto-moderation rule "${cleanName}".`);
      } else {
        await api.createRequestAutoRule(bin.id, payload);
        toast.success(`Created auto-moderation rule "${cleanName}".`);
      }
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save auto-moderation rule."));
    } finally {
      setSaving(false);
    }
  }

  function handleFormSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (currentStep < AUTO_RULE_STEPS.length - 1) {
      handleNext();
      return;
    }
    void submitRule();
  }

  // Merge common genres/certs with any custom ones already present
  const allIncludeGenreOptions = Array.from(new Set<string>([...COMMON_GENRES, ...includeGenres]));
  const allExcludeGenreOptions = Array.from(new Set<string>([...COMMON_GENRES, ...excludeGenres]));
  const allCertOptions = Array.from(
    new Set<string>([...COMMON_CERTIFICATIONS, ...includeCerts, ...excludeCerts]),
  );

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-3xl">
        <DialogHeader className="border-border bg-card/95 shrink-0 gap-3 border-b px-6 pt-5 pb-4 text-start">
          <div className="flex flex-col gap-1">
            <DialogTitle className="flex items-center gap-2">
              <Bot className="text-primary h-5 w-5 shrink-0" />
              {isEdit && editing ? `Edit Auto-Rule — ${editing.name}` : "New Request Auto-Rule"}
            </DialogTitle>
            <DialogDescription>
              Automate request approvals or declines using audience scope, TMDB metadata, maturity
              ratings, genres, cast, studios, and weekly caps.
            </DialogDescription>
          </div>
          <WizardStepper
            steps={AUTO_RULE_STEPS}
            currentStep={currentStep}
            allowJumpAll={isEdit}
            maxReachedStep={maxReachedStep}
            onSelectStep={handleSelectStep}
          />
        </DialogHeader>

        <form onSubmit={handleFormSubmit} className="flex min-h-0 flex-1 flex-col">
          <div ref={bodyRef} className="min-h-0 flex-1 overflow-y-auto px-6 py-5">
            {/* STEP 1: Action & Audience */}
            {currentStep === 0 && (
              <div className="flex flex-col gap-5">
                {/* Quick Starter Templates (Create mode) */}
                {!isEdit && (
                  <div className="border-border/80 bg-surface/60 flex flex-col gap-2.5 rounded-xl border p-3.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="text-muted-foreground flex items-center gap-1.5 text-[0.7rem] font-semibold tracking-wider uppercase">
                        <Sparkles className="text-primary h-3.5 w-3.5" />
                        Quick Starter Templates
                      </div>
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        onClick={resetMetadataFields}
                        className="text-muted-foreground h-6 px-2 text-[0.7rem]"
                      >
                        <RotateCcw className="h-3 w-3" />
                        Clear Conditions
                      </Button>
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {QUICK_PRESETS.map((preset) => {
                        const isSelected = activePresetId === preset.id;
                        return (
                          <button
                            key={preset.id}
                            type="button"
                            onClick={() => applyPreset(preset.id)}
                            className={cn(
                              "inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors",
                              preset.action === "approve"
                                ? isSelected
                                  ? "border-success bg-success/20 text-success-label shadow-2xs"
                                  : "border-success/30 bg-success/8 text-success-label hover:bg-success/15"
                                : isSelected
                                  ? "border-destructive bg-destructive/20 text-destructive-label shadow-2xs"
                                  : "border-destructive/30 bg-destructive/8 text-destructive-label hover:bg-destructive/15",
                            )}
                          >
                            {preset.action === "approve" ? (
                              <CheckCircle2 className="h-3 w-3 shrink-0" />
                            ) : (
                              <XCircle className="h-3 w-3 shrink-0" />
                            )}
                            {preset.label}
                          </button>
                        );
                      })}
                    </div>
                    {(activePresetId === "always_allow_actor" ||
                      activePresetId === "always_allow_director") && (
                      <p className="text-info-label text-[0.72rem]">
                        Template loaded — continue to{" "}
                        <strong>Step 3 (Content, People &amp; Studios)</strong> to add the{" "}
                        {activePresetId === "always_allow_actor" ? "actor" : "director"} name(s).
                      </p>
                    )}
                  </div>
                )}

                {/* Rule Name, Priority & Enabled */}
                <div className="border-border/80 bg-card/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="grid gap-4 sm:grid-cols-4">
                    <div className="flex flex-col gap-1.5 sm:col-span-3">
                      <Label htmlFor="rule-name">Rule Name</Label>
                      <Input
                        id="rule-name"
                        value={name}
                        onChange={(e) => setName(e.target.value)}
                        placeholder="e.g. Block Before 1990, Always Allow Keanu Reeves"
                      />
                    </div>
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="rule-priority">Priority</Label>
                      <Input
                        id="rule-priority"
                        type="number"
                        min={0}
                        max={10000}
                        value={priority}
                        onChange={(e) => setPriority(e.target.value)}
                      />
                      <p className="text-muted-foreground text-[0.68rem]">Lower runs first</p>
                    </div>
                  </div>

                  {/* Enabled Switch — LEFT aligned */}
                  <div className="border-border bg-surface/50 flex items-start gap-2.5 rounded-lg border px-3.5 py-2.5">
                    <Switch
                      id="rule-enabled"
                      checked={enabled}
                      onCheckedChange={setEnabled}
                      className="mt-0.5 shrink-0"
                    />
                    <div className="flex flex-col gap-0.5">
                      <Label htmlFor="rule-enabled" className="cursor-pointer text-xs font-semibold">
                        Rule Enabled
                      </Label>
                      <p className="text-muted-foreground text-[0.7rem]">
                        Leave off to save as a draft — you can test draft rules with Preview Matches
                        (Dry Run) before activating.
                      </p>
                    </div>
                  </div>
                </div>

                {/* Prominent 2-Card Action Picker */}
                <div className="border-border/80 bg-surface/40 flex flex-col gap-3.5 rounded-xl border p-4">
                  <div className="flex flex-col gap-0.5">
                    <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      Action When Matched
                    </Label>
                    <p className="text-muted-foreground text-xs">
                      Decide whether matching requests should be approved automatically or declined.
                    </p>
                  </div>

                  <div className="grid gap-3 sm:grid-cols-2">
                    <button
                      type="button"
                      aria-pressed={action === "approve"}
                      onClick={() => setAction("approve")}
                      className={cn(
                        "flex items-start gap-3 rounded-xl border p-3.5 text-start transition-all",
                        action === "approve"
                          ? "border-success/60 bg-success/12 text-foreground shadow-2xs ring-1 ring-success/30"
                          : "border-border bg-background/60 text-muted-foreground hover:border-success/35 hover:bg-success/5 hover:text-foreground",
                      )}
                    >
                      <span
                        className={cn(
                          "mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg",
                          action === "approve"
                            ? "bg-success/20 text-success-label"
                            : "bg-secondary text-muted-foreground",
                        )}
                      >
                        <CheckCircle2 className="h-4.5 w-4.5" />
                      </span>
                      <div className="flex flex-col gap-0.5">
                        <div className="text-sm font-semibold text-foreground">Auto-Approve</div>
                        <p className="text-muted-foreground text-[0.72rem] leading-snug">
                          Immediately approve matching requests (with an optional weekly per-member
                          cap in Step 2).
                        </p>
                      </div>
                    </button>

                    <button
                      type="button"
                      aria-pressed={action === "decline"}
                      onClick={() => setAction("decline")}
                      className={cn(
                        "flex items-start gap-3 rounded-xl border p-3.5 text-start transition-all",
                        action === "decline"
                          ? "border-destructive/60 bg-destructive/12 text-foreground shadow-2xs ring-1 ring-destructive/30"
                          : "border-border bg-background/60 text-muted-foreground hover:border-destructive/35 hover:bg-destructive/5 hover:text-foreground",
                      )}
                    >
                      <span
                        className={cn(
                          "mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg",
                          action === "decline"
                            ? "bg-destructive/20 text-destructive-label"
                            : "bg-secondary text-muted-foreground",
                        )}
                      >
                        <XCircle className="h-4.5 w-4.5" />
                      </span>
                      <div className="flex flex-col gap-0.5">
                        <div className="text-sm font-semibold text-foreground">Auto-Decline</div>
                        <p className="text-muted-foreground text-[0.72rem] leading-snug">
                          Automatically decline matching requests with a friendly explanation shown
                          to the requester.
                        </p>
                      </div>
                    </button>
                  </div>

                  {action === "decline" && (
                    <div className="border-destructive/25 bg-destructive/6 flex flex-col gap-1.5 rounded-lg border p-3.5">
                      <Label htmlFor="rule-decline-reason">Friendly Decline Reason</Label>
                      <Textarea
                        id="rule-decline-reason"
                        value={declineReason}
                        onChange={(e) => setDeclineReason(e.target.value)}
                        placeholder="e.g. Titles released before 1990 require manager approval — message me if there's a classic you'd love!"
                        rows={2}
                      />
                      <div className="text-muted-foreground flex items-center gap-1.5 text-[0.72rem]">
                        <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
                        Shown on the declined request so the member knows why it wasn&apos;t
                        accepted.
                      </div>
                    </div>
                  )}
                </div>

                {/* Audience / Scope Selector */}
                <div className="border-border/80 bg-surface/40 flex flex-col gap-3.5 rounded-xl border p-4">
                  <div className="flex flex-col gap-1.5">
                    <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      Audience (Applies To)
                    </Label>
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 md:grid-cols-4">
                      {(
                        [
                          {
                            value: "bin",
                            label: `Whole ${terms.group_singular}`,
                            desc: `All members in ${bin.name}`,
                            icon: Boxes,
                            disabled: false,
                          },
                          {
                            value: "sub_group",
                            label: `${terms.subgroup_singular} / Main ${terms.group_singular}`,
                            desc: `Main ${terms.group_singular} or a ${terms.subgroup_singular}`,
                            icon: Layers,
                            disabled: false,
                          },
                          {
                            value: "user",
                            label: "Specific Members",
                            desc:
                              members.length === 0
                                ? `No ${terms.group_singular} members yet`
                                : "Pick 1 or more members",
                            icon: Users,
                            disabled: members.length === 0,
                          },
                          {
                            value: "profile",
                            label: "Specific Profiles",
                            desc:
                              members.length === 0
                                ? `No ${terms.group_singular} members yet`
                                : "Pick 1 or more profiles",
                            icon: UserCircle,
                            disabled: members.length === 0,
                          },
                        ] as const
                      ).map(({ value, label, desc, icon: Icon, disabled }) => {
                        const active = scopeKind === value;
                        return (
                          <button
                            key={value}
                            type="button"
                            disabled={disabled}
                            aria-pressed={active}
                            onClick={() => {
                              setScopeKind(value);
                              if (value === "sub_group" && !targetGroupId) {
                                setTargetGroupId(parentGroup.id);
                              }
                            }}
                            className={cn(
                              "flex items-start gap-2 rounded-lg border px-3 py-2 text-start transition-colors disabled:cursor-not-allowed disabled:opacity-50",
                              active
                                ? "border-primary bg-primary/12 text-foreground shadow-2xs"
                                : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            <Icon
                              className={cn(
                                "mt-0.5 h-4 w-4 shrink-0",
                                active ? "text-primary" : "text-muted-foreground",
                              )}
                            />
                            <div className="min-w-0">
                              <div className="text-xs leading-tight font-semibold">{label}</div>
                              <div className="text-muted-foreground mt-0.5 truncate text-[0.68rem]">
                                {desc}
                              </div>
                            </div>
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  {scopeKind === "sub_group" && (
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="rule-target-group">
                        Target {terms.subgroup_singular} / Main {terms.group_singular}
                      </Label>
                      <Select value={targetGroupId} onValueChange={setTargetGroupId}>
                        <SelectTrigger id="rule-target-group" className="w-full">
                          <SelectValue
                            placeholder={`Choose Main ${terms.group_singular} or ${terms.subgroup_singular}...`}
                          />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value={parentGroup.id}>
                            {parentGroup.name} (Main {terms.group_singular} — direct members)
                          </SelectItem>
                          {subGroups.map((sg) => (
                            <SelectItem key={sg.id} value={sg.id}>
                              {sg.name} ({terms.subgroup_singular})
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </div>
                  )}

                  {scopeKind === "user" && (
                    <div className="flex flex-col gap-2.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <Label htmlFor="rule-target-user">Target Members</Label>
                        <Badge
                          variant={selectedUserIds.length > 0 ? "info" : "outline"}
                          className="tabular-nums"
                        >
                          {selectedUserIds.length} selected
                        </Badge>
                      </div>

                      <div className="flex items-center gap-2">
                        <div className="min-w-0 flex-1">
                          <Select
                            value={pickUserId}
                            onValueChange={setPickUserId}
                            disabled={remainingMembers.length === 0}
                          >
                            <SelectTrigger id="rule-target-user" className="w-full">
                              <SelectValue
                                placeholder={
                                  members.length === 0
                                    ? "No Bin members available"
                                    : remainingMembers.length === 0
                                      ? "All Bin members selected"
                                      : "Choose a Bin member..."
                                }
                              />
                            </SelectTrigger>
                            <SelectContent>
                              {remainingMembers.map((m) => (
                                <SelectItem key={m.id} value={m.id}>
                                  {m.username} ({m.sub_group_name || parentGroup.name})
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                        <Button
                          type="button"
                          size="sm"
                          variant="secondary"
                          disabled={!pickUserId}
                          onClick={() => addUserById(pickUserId)}
                        >
                          <Plus className="h-3.5 w-3.5" />
                          Add
                        </Button>
                      </div>

                      {selectedUserIds.length > 0 ? (
                        <div className="flex flex-wrap gap-1.5">
                          {selectedUserIds.map((uid) => {
                            const m = memberById.get(uid);
                            const label = m ? m.username : `User #${uid}`;
                            return (
                              <span
                                key={uid}
                                className="border-primary/35 bg-primary/12 text-primary inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-xs font-medium"
                              >
                                <span>{label}</span>
                                <button
                                  type="button"
                                  aria-label={`Remove ${label}`}
                                  onClick={() => removeUserById(uid)}
                                  className="rounded-xs opacity-75 transition-opacity hover:opacity-100"
                                >
                                  <X className="h-3 w-3" />
                                </button>
                              </span>
                            );
                          })}
                        </div>
                      ) : (
                        <p className="text-muted-foreground text-[0.7rem]">
                          Pick one or more members above or click a member chip below.
                        </p>
                      )}

                      {remainingMembers.length > 0 && remainingMembers.length <= 12 && (
                        <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                          <span className="text-muted-foreground text-[0.68rem] font-medium">
                            Quick add:
                          </span>
                          {remainingMembers.map((m) => (
                            <button
                              key={`quick-${m.id}`}
                              type="button"
                              onClick={() => addUserById(m.id)}
                              className="border-border bg-background/70 text-muted-foreground hover:border-primary/40 hover:bg-primary/10 hover:text-foreground inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[0.7rem] font-medium transition-colors"
                            >
                              <Plus className="h-2.5 w-2.5" />
                              {m.username}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  {scopeKind === "profile" && (
                    <div className="flex flex-col gap-2.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <Label htmlFor="rule-target-profile">Target Profiles</Label>
                        <Badge
                          variant={selectedProfileKeys.length > 0 ? "info" : "outline"}
                          className="tabular-nums"
                        >
                          {selectedProfileKeys.length} selected
                        </Badge>
                      </div>

                      {profilesError && (
                        <div className="border-destructive/30 bg-destructive/10 text-destructive-label flex items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs">
                          <span>{profilesError}</span>
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            onClick={() => {
                              setProfilesLoadedForBinId(null);
                              setProfilesRetryTick((t) => t + 1);
                            }}
                          >
                            Retry
                          </Button>
                        </div>
                      )}

                      <div className="flex items-center gap-2">
                        <div className="min-w-0 flex-1">
                          <Select
                            value={pickProfileKey}
                            onValueChange={setPickProfileKey}
                            disabled={profilesLoading || remainingProfiles.length === 0}
                          >
                            <SelectTrigger id="rule-target-profile" className="w-full">
                              <SelectValue
                                placeholder={
                                  profilesLoading
                                    ? "Loading Bin member profiles..."
                                    : binProfiles.length === 0
                                      ? "No Bin member profiles available"
                                      : remainingProfiles.length === 0
                                        ? "All member profiles selected"
                                        : "Choose a member profile..."
                                }
                              />
                            </SelectTrigger>
                            <SelectContent>
                              {remainingProfiles.map((prof) => (
                                <SelectItem key={prof.key} value={prof.key}>
                                  {formatProfileOptionLabel(prof)}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>
                        <Button
                          type="button"
                          size="sm"
                          variant="secondary"
                          disabled={!pickProfileKey}
                          onClick={() => addProfileByKey(pickProfileKey)}
                        >
                          {profilesLoading ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <Plus className="h-3.5 w-3.5" />
                          )}
                          Add
                        </Button>
                      </div>

                      {selectedProfileKeys.length > 0 ? (
                        <div className="flex flex-wrap gap-1.5">
                          {selectedProfileKeys.map((pkey) => {
                            const prof = profileByKey.get(pkey);
                            const label = prof ? formatProfileShortLabel(prof) : pkey;
                            return (
                              <span
                                key={pkey}
                                className="border-primary/35 bg-primary/12 text-primary inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-xs font-medium"
                              >
                                <span>{label}</span>
                                <button
                                  type="button"
                                  aria-label={`Remove ${label}`}
                                  onClick={() => removeProfileByKey(pkey)}
                                  className="rounded-xs opacity-75 transition-opacity hover:opacity-100"
                                >
                                  <X className="h-3 w-3" />
                                </button>
                              </span>
                            );
                          })}
                        </div>
                      ) : (
                        <p className="text-muted-foreground text-[0.7rem]">
                          Pick one or more profiles above or click a profile chip below.
                        </p>
                      )}

                      {!profilesLoading &&
                        remainingProfiles.length > 0 &&
                        remainingProfiles.length <= 12 && (
                          <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                            <span className="text-muted-foreground text-[0.68rem] font-medium">
                              Quick add:
                            </span>
                            {remainingProfiles.map((prof) => (
                              <button
                                key={`quick-prof-${prof.key}`}
                                type="button"
                                onClick={() => addProfileByKey(prof.key)}
                                className="border-border bg-background/70 text-muted-foreground hover:border-primary/40 hover:bg-primary/10 hover:text-foreground inline-flex items-center gap-1 rounded-md border px-2 py-0.5 text-[0.7rem] font-medium transition-colors"
                              >
                                <Plus className="h-2.5 w-2.5" />
                                {formatProfileOptionLabel(prof)}
                              </button>
                            ))}
                          </div>
                        )}
                    </div>
                  )}
                </div>
              </div>
            )}

            {/* STEP 2: Format & Quality */}
            {currentStep === 1 && (
              <div className="flex flex-col gap-5">
                {step2Error && (
                  <div className="border-destructive/35 bg-destructive/10 text-destructive-label flex items-center gap-2 rounded-xl border px-3.5 py-2.5 text-xs">
                    <AlertTriangle className="h-4 w-4 shrink-0" />
                    <span>{step2Error}</span>
                  </div>
                )}

                {/* Media Type + Anime Filter + Weekly Request Cap */}
                <div className="border-border/80 bg-card/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="text-muted-foreground flex items-center gap-2 text-xs font-semibold tracking-wider uppercase">
                    <Tag className="text-primary h-3.5 w-3.5" />
                    Media Type, Anime &amp; Weekly Quota
                  </div>

                  <div className="grid gap-4 sm:grid-cols-2">
                    <div className="flex flex-col gap-2">
                      <Label>Media Type</Label>
                      <div className="flex flex-wrap gap-1.5">
                        {(
                          [
                            { value: "any", label: "Any" },
                            { value: "movie", label: "Movies" },
                            { value: "series", label: "Series" },
                          ] as const
                        ).map((opt) => {
                          const active = mediaType === opt.value;
                          return (
                            <button
                              key={opt.value}
                              type="button"
                              aria-pressed={active}
                              onClick={() => setMediaType(opt.value)}
                              className={cn(
                                "rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors",
                                active
                                  ? "border-primary bg-primary text-primary-foreground shadow-2xs"
                                  : "border-border bg-surface/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                              )}
                            >
                              {opt.label}
                            </button>
                          );
                        })}
                      </div>
                    </div>

                    <div className="flex flex-col gap-2">
                      <Label>Anime Filter</Label>
                      <div className="flex flex-wrap gap-1.5">
                        {(
                          [
                            { value: "any", label: "Any" },
                            { value: "only_anime", label: "Anime only" },
                            { value: "exclude_anime", label: "Exclude anime" },
                          ] as const
                        ).map((opt) => {
                          const active = animeFilter === opt.value;
                          return (
                            <button
                              key={opt.value}
                              type="button"
                              aria-pressed={active}
                              onClick={() => setAnimeFilter(opt.value)}
                              className={cn(
                                "rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors",
                                active
                                  ? "border-primary bg-primary text-primary-foreground shadow-2xs"
                                  : "border-border bg-surface/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                              )}
                            >
                              {opt.label}
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  </div>

                  {action === "approve" ? (
                    <div className="border-border/60 flex flex-col gap-1.5 border-t pt-3.5">
                      <Label htmlFor="rule-max-week">
                        Weekly Request Cap (Auto-Approvals per member)
                      </Label>
                      <div className="flex flex-wrap items-center gap-3">
                        <Input
                          id="rule-max-week"
                          type="number"
                          min={0}
                          max={500}
                          value={maxPerWeek}
                          onChange={(e) => setMaxPerWeek(e.target.value)}
                          className="w-32 tabular-nums"
                        />
                        <div className="flex flex-wrap gap-1.5">
                          {[
                            { label: "Unlimited (0)", value: "0" },
                            { label: "3 / wk", value: "3" },
                            { label: "5 / wk", value: "5" },
                            { label: "10 / wk", value: "10" },
                          ].map((chip) => (
                            <button
                              key={chip.value}
                              type="button"
                              onClick={() => setMaxPerWeek(chip.value)}
                              className={cn(
                                "rounded-md border px-2 py-1 text-[0.7rem] font-medium transition-colors",
                                maxPerWeek === chip.value
                                  ? "border-primary/50 bg-primary/15 text-primary"
                                  : "border-border bg-surface/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                              )}
                            >
                              {chip.label}
                            </button>
                          ))}
                        </div>
                      </div>
                      <p className="text-muted-foreground text-[0.7rem]">
                        Set to <strong>0</strong> for unlimited auto-approvals. Once a member hits
                        their weekly cap, additional requests wait for manual approval.
                      </p>
                    </div>
                  ) : (
                    <p className="border-border/60 text-muted-foreground border-t pt-3 text-xs">
                      Weekly request caps apply only to <strong>Auto-Approve</strong> rules.
                    </p>
                  )}
                </div>

                {/* Release Era & Statuses */}
                <div className="border-border/80 bg-card/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="text-muted-foreground flex items-center gap-2 text-xs font-semibold tracking-wider uppercase">
                    <Calendar className="text-primary h-3.5 w-3.5" />
                    Release Era &amp; Status
                  </div>

                  <div className="flex flex-col gap-1.5">
                    <div className="grid gap-4 sm:grid-cols-2">
                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="rule-min-year">Min Release Year</Label>
                        <Input
                          id="rule-min-year"
                          type="number"
                          min={1870}
                          max={2150}
                          value={minYear}
                          onChange={(e) => setMinYear(e.target.value)}
                          placeholder="e.g. 1990"
                        />
                      </div>
                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="rule-max-year">Max Release Year</Label>
                        <Input
                          id="rule-max-year"
                          type="number"
                          min={1870}
                          max={2150}
                          value={maxYear}
                          onChange={(e) => setMaxYear(e.target.value)}
                          placeholder="e.g. 1989"
                        />
                      </div>
                    </div>
                    <p className="text-muted-foreground text-[0.7rem]">
                      Tip: Max Year <strong>1989</strong> + Auto-Decline = block anything released
                      before 1990.
                    </p>
                  </div>

                  {/* Release Statuses Checkboxes — LEFT-aligned directly next to labels */}
                  <div className="flex flex-col gap-2">
                    <Label>
                      Release Statuses{" "}
                      <span className="text-muted-foreground font-normal">
                        (leave all unchecked for any status)
                      </span>
                    </Label>
                    <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                      {RELEASE_STATUSES.map((st) => {
                        const checked = releaseStatuses.some(
                          (s) => s.toLowerCase() === st.toLowerCase(),
                        );
                        const checkboxId = `rule-status-${st.toLowerCase().replace(/\s+/g, "-")}`;
                        return (
                          <div
                            key={st}
                            className={cn(
                              "flex items-center gap-2 rounded-lg border px-3 py-2 transition-colors",
                              checked
                                ? "border-primary/50 bg-primary/10"
                                : "border-border bg-background/60 hover:bg-accent/50",
                            )}
                          >
                            <Checkbox
                              id={checkboxId}
                              checked={checked}
                              onCheckedChange={(state) =>
                                handleToggleReleaseStatus(st, state === true)
                              }
                              className="shrink-0"
                            />
                            <Label
                              htmlFor={checkboxId}
                              className="cursor-pointer text-xs font-medium"
                            >
                              {st}
                            </Label>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                </div>

                {/* TMDB Rating, Runtime & Seasons */}
                <div className="border-border/80 bg-card/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="text-muted-foreground flex items-center gap-2 text-xs font-semibold tracking-wider uppercase">
                    <Star className="text-primary h-3.5 w-3.5" />
                    TMDB Rating, Runtime &amp; Season Limits
                  </div>

                  <div className="grid gap-4 sm:grid-cols-3">
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="rule-min-rating">Min TMDB Rating (0.1–10)</Label>
                      <Input
                        id="rule-min-rating"
                        type="number"
                        step="0.1"
                        min={0.1}
                        max={10}
                        value={minRating}
                        onChange={(e) => setMinRating(e.target.value)}
                        placeholder="e.g. 7.0"
                      />
                    </div>
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="rule-max-rating">Max TMDB Rating (0.1–10)</Label>
                      <Input
                        id="rule-max-rating"
                        type="number"
                        step="0.1"
                        min={0.1}
                        max={10}
                        value={maxRating}
                        onChange={(e) => setMaxRating(e.target.value)}
                        placeholder="e.g. 5.0"
                      />
                    </div>
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="rule-min-votes">Min Vote Count</Label>
                      <Input
                        id="rule-min-votes"
                        type="number"
                        min={0}
                        value={minVoteCount}
                        onChange={(e) => setMinVoteCount(e.target.value)}
                        placeholder="e.g. 200"
                      />
                    </div>
                  </div>

                  <div className="grid gap-4 sm:grid-cols-2">
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="rule-min-runtime">Min Runtime (minutes)</Label>
                      <Input
                        id="rule-min-runtime"
                        type="number"
                        min={0}
                        max={2000}
                        value={minRuntime}
                        onChange={(e) => setMinRuntime(e.target.value)}
                        placeholder="e.g. 60"
                      />
                    </div>
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="rule-max-runtime">Max Runtime (minutes)</Label>
                      <Input
                        id="rule-max-runtime"
                        type="number"
                        min={0}
                        max={2000}
                        value={maxRuntime}
                        onChange={(e) => setMaxRuntime(e.target.value)}
                        placeholder="e.g. 180"
                      />
                    </div>
                  </div>

                  {mediaType !== "movie" && (
                    <div className="grid gap-4 sm:grid-cols-2">
                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="rule-min-seasons">Min Seasons (TV Series)</Label>
                        <Input
                          id="rule-min-seasons"
                          type="number"
                          min={1}
                          max={200}
                          value={minSeasons}
                          onChange={(e) => setMinSeasons(e.target.value)}
                          placeholder="e.g. 8"
                        />
                      </div>
                      <div className="flex flex-col gap-1.5">
                        <Label htmlFor="rule-max-seasons">Max Seasons (TV Series)</Label>
                        <Input
                          id="rule-max-seasons"
                          type="number"
                          min={1}
                          max={200}
                          value={maxSeasons}
                          onChange={(e) => setMaxSeasons(e.target.value)}
                          placeholder="e.g. 3"
                        />
                      </div>
                    </div>
                  )}
                </div>
              </div>
            )}

            {/* STEP 3: Content, People & Studios */}
            {currentStep === 2 && (
              <div className="flex flex-col gap-5">
                {/* Genres & Maturity Certifications */}
                <div className="border-border/80 bg-card/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="text-muted-foreground flex items-center gap-2 text-xs font-semibold tracking-wider uppercase">
                    <Film className="text-primary h-3.5 w-3.5" />
                    Genres &amp; Maturity Certifications
                  </div>

                  {/* Include Genres */}
                  <div className="flex flex-col gap-2">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Label>
                        Include Genres{" "}
                        <span className="text-muted-foreground font-normal">
                          (matches if title has ANY)
                        </span>
                      </Label>
                      {includeGenres.length > 0 && (
                        <Badge variant="success" className="tabular-nums">
                          {includeGenres.length} selected
                        </Badge>
                      )}
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {allIncludeGenreOptions.map((genre) => {
                        const active = includeGenres.some(
                          (g) => g.toLowerCase() === genre.toLowerCase(),
                        );
                        return (
                          <button
                            key={`inc-g-${genre}`}
                            type="button"
                            aria-pressed={active}
                            onClick={() => handleToggleIncludeGenre(genre)}
                            className={cn(
                              "rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors",
                              active
                                ? "border-success/50 bg-success/15 text-success-label"
                                : "border-border bg-surface/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            {genre}
                          </button>
                        );
                      })}
                    </div>
                    <div className="flex items-center gap-2 pt-0.5">
                      <Input
                        value={customIncludeGenre}
                        onChange={(e) => setCustomIncludeGenre(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter") {
                            e.preventDefault();
                            handleAddCustomGenre("include");
                          }
                        }}
                        placeholder="Add custom include genre (e.g. Sci-Fi & Fantasy, History)"
                        className="h-8 text-xs"
                      />
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() => handleAddCustomGenre("include")}
                        disabled={!customIncludeGenre.trim()}
                      >
                        <Plus className="h-3.5 w-3.5" />
                        Add
                      </Button>
                    </div>
                  </div>

                  {/* Exclude Genres */}
                  <div className="border-border/60 flex flex-col gap-2 border-t pt-3.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Label>
                        Exclude Genres{" "}
                        <span className="text-muted-foreground font-normal">
                          (skips rule if title has ANY)
                        </span>
                      </Label>
                      {excludeGenres.length > 0 && (
                        <Badge variant="dangerSoft" className="tabular-nums">
                          {excludeGenres.length} excluded
                        </Badge>
                      )}
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {allExcludeGenreOptions.map((genre) => {
                        const active = excludeGenres.some(
                          (g) => g.toLowerCase() === genre.toLowerCase(),
                        );
                        return (
                          <button
                            key={`exc-g-${genre}`}
                            type="button"
                            aria-pressed={active}
                            onClick={() => handleToggleExcludeGenre(genre)}
                            className={cn(
                              "rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors",
                              active
                                ? "border-destructive/50 bg-destructive/15 text-destructive-label"
                                : "border-border bg-surface/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            {genre}
                          </button>
                        );
                      })}
                    </div>
                    <div className="flex items-center gap-2 pt-0.5">
                      <Input
                        value={customExcludeGenre}
                        onChange={(e) => setCustomExcludeGenre(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === "Enter") {
                            e.preventDefault();
                            handleAddCustomGenre("exclude");
                          }
                        }}
                        placeholder="Add custom exclude genre..."
                        className="h-8 text-xs"
                      />
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        onClick={() => handleAddCustomGenre("exclude")}
                        disabled={!customExcludeGenre.trim()}
                      >
                        <Plus className="h-3.5 w-3.5" />
                        Add
                      </Button>
                    </div>
                  </div>

                  {/* Include Certifications */}
                  <div className="border-border/60 flex flex-col gap-2 border-t pt-3.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Label>
                        Include Certifications{" "}
                        <span className="text-muted-foreground font-normal">
                          (matches if rated ANY of these)
                        </span>
                      </Label>
                      {includeCerts.length > 0 && (
                        <Badge variant="success" className="tabular-nums">
                          {includeCerts.length} selected
                        </Badge>
                      )}
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {allCertOptions.map((cert) => {
                        const active = includeCerts.some(
                          (c) => c.toLowerCase() === cert.toLowerCase(),
                        );
                        return (
                          <button
                            key={`inc-c-${cert}`}
                            type="button"
                            aria-pressed={active}
                            onClick={() => handleToggleIncludeCert(cert)}
                            className={cn(
                              "rounded-lg border px-2.5 py-1 text-xs font-semibold transition-colors",
                              active
                                ? "border-success/50 bg-success/15 text-success-label"
                                : "border-border bg-surface/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            {cert}
                          </button>
                        );
                      })}
                    </div>
                  </div>

                  {/* Exclude Certifications */}
                  <div className="border-border/60 flex flex-col gap-2 border-t pt-3.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Label>
                        Exclude Certifications{" "}
                        <span className="text-muted-foreground font-normal">
                          (skips rule if rated ANY of these)
                        </span>
                      </Label>
                      {excludeCerts.length > 0 && (
                        <Badge variant="dangerSoft" className="tabular-nums">
                          {excludeCerts.length} excluded
                        </Badge>
                      )}
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {allCertOptions.map((cert) => {
                        const active = excludeCerts.some(
                          (c) => c.toLowerCase() === cert.toLowerCase(),
                        );
                        return (
                          <button
                            key={`exc-c-${cert}`}
                            type="button"
                            aria-pressed={active}
                            onClick={() => handleToggleExcludeCert(cert)}
                            className={cn(
                              "rounded-lg border px-2.5 py-1 text-xs font-semibold transition-colors",
                              active
                                ? "border-destructive/50 bg-destructive/15 text-destructive-label"
                                : "border-border bg-surface/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                            )}
                          >
                            {cert}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>

                {/* People, Studios & Keywords (Pill Inputs — NEVER CSV!) */}
                <div className="border-border/80 bg-card/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div className="text-muted-foreground flex items-center gap-2 text-xs font-semibold tracking-wider uppercase">
                    <Users className="text-primary h-3.5 w-3.5" />
                    People, Studios &amp; Keywords
                  </div>

                  <PillListInput
                    id="rule-actors"
                    label="Actors / Cast"
                    placeholder="Type an actor name (e.g. Keanu Reeves) and click Add"
                    helper="Matches if any listed actor appears in the title's TMDB cast. Press Enter or click Add."
                    items={actors}
                    draft={actorDraft}
                    onDraftChange={setActorDraft}
                    onAdd={() => handleAddPill(actorDraft, setActors, setActorDraft)}
                    onRemove={(item) => setActors((prev) => removeStringFromList(prev, item))}
                    inputRef={actorsInputRef}
                  />

                  <PillListInput
                    id="rule-directors"
                    label="Directors / Creators"
                    placeholder="Type a director or creator (e.g. Christopher Nolan)"
                    helper="Matches movie directors or TV show creators from TMDB credits."
                    items={directors}
                    draft={directorDraft}
                    onDraftChange={setDirectorDraft}
                    onAdd={() => handleAddPill(directorDraft, setDirectors, setDirectorDraft)}
                    onRemove={(item) => setDirectors((prev) => removeStringFromList(prev, item))}
                    inputRef={directorsInputRef}
                  />

                  <PillListInput
                    id="rule-studios"
                    label="Studios / Networks"
                    placeholder="Type a studio or network (e.g. Pixar, A24, HBO)"
                    helper="Matches production companies or broadcast networks."
                    items={studios}
                    draft={studioDraft}
                    onDraftChange={setStudioDraft}
                    onAdd={() => handleAddPill(studioDraft, setStudios, setStudioDraft)}
                    onRemove={(item) => setStudios((prev) => removeStringFromList(prev, item))}
                  />

                  <div className="grid gap-4 sm:grid-cols-2">
                    <PillListInput
                      id="rule-inc-keywords"
                      label="Include Keywords"
                      placeholder="e.g. superhero"
                      helper="Matches against title & overview text."
                      items={includeKeywords}
                      draft={includeKeywordDraft}
                      onDraftChange={setIncludeKeywordDraft}
                      onAdd={() =>
                        handleAddPill(
                          includeKeywordDraft,
                          setIncludeKeywords,
                          setIncludeKeywordDraft,
                        )
                      }
                      onRemove={(item) =>
                        setIncludeKeywords((prev) => removeStringFromList(prev, item))
                      }
                    />
                    <PillListInput
                      id="rule-exc-keywords"
                      label="Exclude Keywords"
                      placeholder="e.g. camrip"
                      helper="Skips rule if matched in title or overview."
                      items={excludeKeywords}
                      draft={excludeKeywordDraft}
                      onDraftChange={setExcludeKeywordDraft}
                      onAdd={() =>
                        handleAddPill(
                          excludeKeywordDraft,
                          setExcludeKeywords,
                          setExcludeKeywordDraft,
                        )
                      }
                      onRemove={(item) =>
                        setExcludeKeywords((prev) => removeStringFromList(prev, item))
                      }
                      tone="exclude"
                    />
                  </div>
                </div>
              </div>
            )}

            {/* STEP 4: Review & Save */}
            {currentStep === 3 && (
              <div className="flex flex-col gap-5">
                {/* Catch-All Warning Banner if zero metadata conditions are set */}
                {reviewSummary.isCatchAll && (
                  <div className="border-warning/40 bg-warning/10 text-warning-label flex items-start gap-2.5 rounded-xl border px-4 py-3 text-xs">
                    <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                    <div className="flex flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-semibold">Catch-All Rule Detected</span>
                        <Badge variant="warning" className="text-[0.65rem]">
                          No Metadata Filters
                        </Badge>
                      </div>
                      <p className="leading-relaxed">
                        You haven&apos;t set any media type, year, rating, genre, certification, or
                        people filters. This rule will match{" "}
                        <strong>every request</strong> from the selected audience (in priority
                        order).
                      </p>
                    </div>
                  </div>
                )}

                {/* Plain-English Rule Summary Card */}
                <div className="border-primary/30 bg-card flex flex-col gap-4 rounded-xl border p-5 shadow-2xs">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <ShieldCheck className="text-primary h-4.5 w-4.5 shrink-0" />
                      <h3 className="text-sm font-semibold text-foreground">
                        {name.trim() || "Untitled Auto-Rule"}
                      </h3>
                    </div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <Badge variant="outline" className="tabular-nums">
                        Priority #{reviewSummary.parsedPriority}
                      </Badge>
                      <Badge variant={enabled ? "success" : "secondary"}>
                        {enabled ? "Enabled" : "Draft (Disabled)"}
                      </Badge>
                      <Badge variant={action === "approve" ? "success" : "dangerSoft"}>
                        {action === "approve" ? (
                          <>
                            <CheckCircle2 className="h-3 w-3" />
                            Auto-Approve
                          </>
                        ) : (
                          <>
                            <XCircle className="h-3 w-3" />
                            Auto-Decline
                          </>
                        )}
                      </Badge>
                    </div>
                  </div>

                  {/* Plain-English Sentence */}
                  <p
                    className={cn(
                      "rounded-lg border px-3.5 py-2.5 text-xs leading-relaxed text-foreground",
                      action === "approve"
                        ? "border-success/25 bg-success/8"
                        : "border-destructive/25 bg-destructive/8",
                    )}
                  >
                    {reviewSummary.sentence}
                  </p>

                  {/* Structured Summary Grid */}
                  <dl className="grid gap-2.5 text-xs sm:grid-cols-2">
                    <div className="border-border/60 bg-surface/35 flex flex-col gap-0.5 rounded-lg border px-3 py-2.5">
                      <dt className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        Audience
                      </dt>
                      <dd className="text-foreground font-medium">{reviewSummary.audienceLabel}</dd>
                    </div>

                    <div className="border-border/60 bg-surface/35 flex flex-col gap-0.5 rounded-lg border px-3 py-2.5">
                      <dt className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        {action === "approve" ? "Weekly Cap" : "Decline Reason"}
                      </dt>
                      <dd className="text-foreground font-medium">
                        {action === "approve"
                          ? reviewSummary.parsedCap > 0
                            ? `Up to ${reviewSummary.parsedCap} auto-approvals / week per member`
                            : "Unlimited auto-approvals per week"
                          : declineReason.trim() || "Default Bin auto-decline message"}
                      </dd>
                    </div>

                    <div className="border-border/60 bg-surface/35 flex flex-col gap-0.5 rounded-lg border px-3 py-2.5">
                      <dt className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        Format &amp; Release Status
                      </dt>
                      <dd className="text-foreground font-medium">
                        {reviewSummary.mediaLabel}
                        {reviewSummary.animeLabel ? ` · ${reviewSummary.animeLabel}` : ""}
                        {releaseStatuses.length > 0 ? ` · ${releaseStatuses.join(", ")}` : ""}
                      </dd>
                    </div>

                    <div className="border-border/60 bg-surface/35 flex flex-col gap-0.5 rounded-lg border px-3 py-2.5">
                      <dt className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        Year, Rating &amp; Length
                      </dt>
                      <dd className="text-foreground font-medium">
                        {[
                          reviewSummary.yearText ? `Year ${reviewSummary.yearText}` : null,
                          reviewSummary.ratingText ? `TMDB ${reviewSummary.ratingText}` : null,
                          reviewSummary.minVotes ? `${reviewSummary.minVotes}+ votes` : null,
                          reviewSummary.runtimeText
                            ? `Runtime ${reviewSummary.runtimeText}`
                            : null,
                          reviewSummary.seasonsText
                            ? `Seasons ${reviewSummary.seasonsText}`
                            : null,
                        ]
                          .filter(Boolean)
                          .join(" · ") || "Any year, rating, and length"}
                      </dd>
                    </div>
                  </dl>

                  {/* Active Content / People / Keyword Pills */}
                  {(reviewSummary.effectiveIncGenres.length > 0 ||
                    reviewSummary.effectiveExcGenres.length > 0 ||
                    includeCerts.length > 0 ||
                    excludeCerts.length > 0 ||
                    reviewSummary.effectiveActors.length > 0 ||
                    reviewSummary.effectiveDirectors.length > 0 ||
                    reviewSummary.effectiveStudios.length > 0 ||
                    reviewSummary.effectiveIncKeywords.length > 0 ||
                    reviewSummary.effectiveExcKeywords.length > 0) && (
                    <div className="border-border/60 flex flex-col gap-2.5 border-t pt-3 text-xs">
                      <div className="text-muted-foreground text-[0.68rem] font-semibold uppercase">
                        Active Content, People &amp; Studio Filters
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {reviewSummary.effectiveIncGenres.map((g) => (
                          <Badge key={`rev-ig-${g}`} variant="success">
                            Genre: {g}
                          </Badge>
                        ))}
                        {reviewSummary.effectiveExcGenres.map((g) => (
                          <Badge key={`rev-eg-${g}`} variant="dangerSoft">
                            Not Genre: {g}
                          </Badge>
                        ))}
                        {includeCerts.map((c) => (
                          <Badge key={`rev-ic-${c}`} variant="success">
                            Rated: {c}
                          </Badge>
                        ))}
                        {excludeCerts.map((c) => (
                          <Badge key={`rev-ec-${c}`} variant="dangerSoft">
                            Not Rated: {c}
                          </Badge>
                        ))}
                        {reviewSummary.effectiveActors.map((a) => (
                          <Badge key={`rev-act-${a}`} variant="secondary">
                            Actor: {a}
                          </Badge>
                        ))}
                        {reviewSummary.effectiveDirectors.map((d) => (
                          <Badge key={`rev-dir-${d}`} variant="secondary">
                            Director: {d}
                          </Badge>
                        ))}
                        {reviewSummary.effectiveStudios.map((s) => (
                          <Badge key={`rev-stu-${s}`} variant="secondary">
                            Studio: {s}
                          </Badge>
                        ))}
                        {reviewSummary.effectiveIncKeywords.map((k) => (
                          <Badge key={`rev-ik-${k}`} variant="info">
                            Keyword: {k}
                          </Badge>
                        ))}
                        {reviewSummary.effectiveExcKeywords.map((k) => (
                          <Badge key={`rev-ek-${k}`} variant="dangerSoft">
                            Exclude: {k}
                          </Badge>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
              </div>
            )}
          </div>

          <WizardFooter
            currentStep={currentStep}
            totalSteps={AUTO_RULE_STEPS.length}
            busy={saving}
            canAdvance={canAdvanceCurrentStep}
            submitLabel={isEdit ? "Save Changes" : "Create Auto-Rule"}
            savingLabel="Saving..."
            onCancel={() => onOpenChange(false)}
            onBack={handleBack}
            onNext={handleNext}
            extraAction={
              isEdit && currentStep < AUTO_RULE_STEPS.length - 1 ? (
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={saving || Boolean(step1Error || step2Error)}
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
