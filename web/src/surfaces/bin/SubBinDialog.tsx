import { AlertTriangle, Info } from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { Button } from "@/components/ui/button";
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
import { Textarea } from "@/components/ui/textarea";
import { formatLimit, formatQuality, normalizeQualityValue } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import type { AccessGroup, SubBinInput } from "@/types";

interface SubBinDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  parentGroup: AccessGroup;
  editingSubBin: AccessGroup | null;
  onSaved: () => Promise<void> | void;
}

const QUALITY_OPTIONS = [
  { value: "__inherit__", label: "Inherit parent ceiling", rank: 999 },
  { value: "4k", label: "4K (2160p)", rank: 5 },
  { value: "1440p", label: "1440p", rank: 4 },
  { value: "1080p", label: "1080p", rank: 3 },
  { value: "720p", label: "720p", rank: 2 },
  { value: "480p", label: "480p", rank: 1 },
] as const;

const EVICTION_OPTIONS = [
  { value: "none", label: "No eviction" },
  { value: "longest_remaining", label: "Longest remaining" },
  { value: "shortest_remaining", label: "Shortest remaining" },
  { value: "newest_started", label: "Newest started" },
  { value: "oldest_started", label: "Oldest started" },
];

function qualityRank(q: string | null | undefined): number {
  const norm = normalizeQualityValue(q);
  switch (norm) {
    case "480p":
    case "sd":
      return 1;
    case "720p":
      return 2;
    case "1080p":
      return 3;
    case "1440p":
      return 4;
    case "4k":
      return 5;
    default:
      // "" or "original" = uncapped
      return 6;
  }
}

function minPositive(...nums: Array<number | null | undefined>): number | null {
  let out: number | null = null;
  for (const n of nums) {
    if (typeof n === "number" && Number.isFinite(n) && n > 0) {
      out = out === null ? n : Math.min(out, n);
    }
  }
  return out;
}

function parseNonNegInt(raw: string): number {
  const n = Number.parseInt(raw, 10);
  if (!Number.isFinite(n) || n < 0) return 0;
  return n;
}

export function SubBinDialog({
  open,
  onOpenChange,
  binId,
  parentGroup,
  editingSubBin,
  onSaved,
}: SubBinDialogProps) {
  const { terms } = useTerms();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [quality, setQuality] = useState("__inherit__");
  const [groupMaxStreams, setGroupMaxStreams] = useState("2");
  const [groupMaxTranscodes, setGroupMaxTranscodes] = useState("1");
  const [maxStreams, setMaxStreams] = useState("2");
  const [maxTranscodes, setMaxTranscodes] = useState("1");
  const [streamPriority, setStreamPriority] = useState("0");
  const [evictionPolicy, setEvictionPolicy] = useState("none");
  const [evictPausedFirst, setEvictPausedFirst] = useState(true);
  const [maxProfiles, setMaxProfiles] = useState("4");

  const [transcodeAllowed, setTranscodeAllowed] = useState(true);
  const [audioTranscodeAllowed, setAudioTranscodeAllowed] = useState(true);
  const [downloadAllowed, setDownloadAllowed] = useState(false);
  const [requestsAllowed, setRequestsAllowed] = useState(true);

  const [saving, setSaving] = useState(false);
  const prevOpenRef = useRef(false);
  const prevEditIdRef = useRef<string | null>(null);

  const parentGroupStreamsCap =
    parentGroup.group_max_streams > 0 ? parentGroup.group_max_streams : null;
  const parentGroupTranscodesCap =
    parentGroup.group_max_transcodes > 0 ? parentGroup.group_max_transcodes : null;
  const parentMemberStreamsBaseCap = minPositive(
    parentGroup.max_streams,
    parentGroup.group_max_streams,
  );
  const parentMemberTranscodesBaseCap = minPositive(
    parentGroup.max_transcodes,
    parentGroup.group_max_transcodes,
  );
  const parentProfilesCap = parentGroup.max_profiles > 0 ? parentGroup.max_profiles : null;
  const parentQualRank = qualityRank(parentGroup.max_playback_quality);

  const allowedQualityOptions = useMemo(
    () =>
      QUALITY_OPTIONS.filter(
        (opt) => opt.value === "__inherit__" || opt.rank <= parentQualRank,
      ),
    [parentQualRank],
  );

  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    const prevEditId = prevEditIdRef.current;
    const currentEditId = editingSubBin?.id ?? null;
    prevOpenRef.current = open;
    prevEditIdRef.current = open ? currentEditId : null;

    if (!open) return;
    if (wasOpen && prevEditId === currentEditId) return;

    if (editingSubBin) {
      setName(editingSubBin.name);
      setDescription(editingSubBin.description || "");
      const normQ = normalizeQualityValue(editingSubBin.max_playback_quality);
      const q =
        normQ &&
        normQ !== "original" &&
        QUALITY_OPTIONS.some((opt) => opt.value === normQ)
          ? normQ
          : "__inherit__";
      setQuality(
        q === "__inherit__" || qualityRank(q) <= parentQualRank ? q : "__inherit__",
      );
      setGroupMaxStreams(String(editingSubBin.group_max_streams ?? 0));
      setGroupMaxTranscodes(String(editingSubBin.group_max_transcodes ?? 0));
      setMaxStreams(String(editingSubBin.max_streams ?? 0));
      setMaxTranscodes(String(editingSubBin.max_transcodes ?? 0));
      setStreamPriority(String(editingSubBin.stream_priority ?? 0));
      setEvictionPolicy(editingSubBin.group_eviction_policy || "none");
      setEvictPausedFirst(editingSubBin.group_evict_paused_first);
      setMaxProfiles(
        String(
          editingSubBin.max_profiles != null
            ? editingSubBin.max_profiles
            : parentProfilesCap ?? 0,
        ),
      );
      setTranscodeAllowed(editingSubBin.transcode_allowed);
      setAudioTranscodeAllowed(editingSubBin.audio_transcode_allowed);
      setDownloadAllowed(editingSubBin.download_allowed);
      setRequestsAllowed(editingSubBin.requests_allowed);
    } else {
      const defGroupStreams = parentGroupStreamsCap ?? 2;
      const defGroupTranscodes = parentGroupTranscodesCap ?? 1;
      const defMemberStreams =
        minPositive(parentGroup.max_streams, defGroupStreams) ?? Math.min(2, defGroupStreams);
      const defMemberTranscodes =
        minPositive(parentGroup.max_transcodes, defGroupTranscodes) ??
        Math.min(1, defGroupTranscodes);
      setName("");
      setDescription("");
      setQuality("__inherit__");
      setGroupMaxStreams(String(defGroupStreams));
      setGroupMaxTranscodes(String(defGroupTranscodes));
      setMaxStreams(String(defMemberStreams));
      setMaxTranscodes(String(defMemberTranscodes));
      setStreamPriority(String(parentGroup.stream_priority || 0));
      setEvictionPolicy(parentGroup.group_eviction_policy || "none");
      setEvictPausedFirst(parentGroup.group_evict_paused_first);
      setMaxProfiles(String(parentProfilesCap ?? 4));
      setTranscodeAllowed(parentGroup.transcode_allowed);
      setAudioTranscodeAllowed(parentGroup.audio_transcode_allowed);
      setDownloadAllowed(parentGroup.download_allowed);
      setRequestsAllowed(parentGroup.requests_allowed);
    }
  }, [
    open,
    editingSubBin,
    parentGroup,
    parentGroupStreamsCap,
    parentGroupTranscodesCap,
    parentProfilesCap,
    parentQualRank,
  ]);

  const gStrVal = parseNonNegInt(groupMaxStreams);
  const gTxVal = parseNonNegInt(groupMaxTranscodes);
  const uStrVal = parseNonNegInt(maxStreams);
  const uTxVal = parseNonNegInt(maxTranscodes);
  const profVal = parseNonNegInt(maxProfiles);

  // Effective upper bounds for per-member inputs respect both parent group AND this subgroup's pool.
  const memberStreamsCap = minPositive(parentMemberStreamsBaseCap, gStrVal);
  const memberTranscodesCap = minPositive(parentMemberTranscodesBaseCap, gTxVal);

  const validationErrors = useMemo(() => {
    const errs: {
      groupStreams?: string;
      groupTranscodes?: string;
      memberStreams?: string;
      memberTranscodes?: string;
      profiles?: string;
      quality?: string;
    } = {};

    if (parentGroupStreamsCap !== null) {
      if (gStrVal === 0) {
        errs.groupStreams = `${terms.subgroup_singular} streams cannot be unlimited (0) — parent ${terms.group_singular} cap is ${parentGroupStreamsCap}.`;
      } else if (gStrVal > parentGroupStreamsCap) {
        errs.groupStreams = `${terms.subgroup_singular} streams (${gStrVal}) cannot exceed parent ${terms.group_singular} max (${parentGroupStreamsCap}).`;
      }
    }

    if (parentGroupTranscodesCap !== null) {
      if (gTxVal === 0) {
        errs.groupTranscodes = `${terms.subgroup_singular} transcodes cannot be unlimited (0) — parent ${terms.group_singular} cap is ${parentGroupTranscodesCap}.`;
      } else if (gTxVal > parentGroupTranscodesCap) {
        errs.groupTranscodes = `${terms.subgroup_singular} transcodes (${gTxVal}) cannot exceed parent ${terms.group_singular} max (${parentGroupTranscodesCap}).`;
      }
    }

    if (memberStreamsCap !== null) {
      if (uStrVal === 0) {
        errs.memberStreams = `Per-member streams cannot be unlimited (0) — effective max is ${memberStreamsCap}.`;
      } else if (uStrVal > memberStreamsCap) {
        const reason =
          gStrVal > 0 && uStrVal > gStrVal
            ? `${terms.subgroup_singular} streams (${gStrVal})`
            : `parent ${terms.group_singular} max (${memberStreamsCap})`;
        errs.memberStreams = `Per-member streams (${uStrVal}) cannot exceed ${reason}.`;
      }
    }

    if (memberTranscodesCap !== null) {
      if (uTxVal === 0) {
        errs.memberTranscodes = `Per-member transcodes cannot be unlimited (0) — effective max is ${memberTranscodesCap}.`;
      } else if (uTxVal > memberTranscodesCap) {
        const reason =
          gTxVal > 0 && uTxVal > gTxVal
            ? `${terms.subgroup_singular} transcodes (${gTxVal})`
            : `parent ${terms.group_singular} max (${memberTranscodesCap})`;
        errs.memberTranscodes = `Per-member transcodes (${uTxVal}) cannot exceed ${reason}.`;
      }
    }

    if (parentProfilesCap !== null) {
      if (profVal === 0) {
        errs.profiles = `Max profiles cannot be unlimited (0) — parent ${terms.group_singular} cap is ${parentProfilesCap}.`;
      } else if (profVal > parentProfilesCap) {
        errs.profiles = `Max profiles (${profVal}) cannot exceed parent ${terms.group_singular} max (${parentProfilesCap}).`;
      }
    }

    if (quality !== "__inherit__" && qualityRank(quality) > parentQualRank) {
      errs.quality = `Quality (${formatQuality(quality)}) exceeds parent ${terms.group_singular} ceiling (${formatQuality(parentGroup.max_playback_quality)}).`;
    }

    return errs;
  }, [
    parentGroupStreamsCap,
    parentGroupTranscodesCap,
    memberStreamsCap,
    memberTranscodesCap,
    parentProfilesCap,
    parentQualRank,
    parentGroup.max_playback_quality,
    gStrVal,
    gTxVal,
    uStrVal,
    uTxVal,
    profVal,
    quality,
    terms.group_singular,
    terms.subgroup_singular,
  ]);

  const errorMessages = Object.values(validationErrors).filter(Boolean) as string[];
  const hasValidationErrors = errorMessages.length > 0;

  function handleClampAll() {
    let nextGStr = gStrVal;
    if (parentGroupStreamsCap !== null && (nextGStr === 0 || nextGStr > parentGroupStreamsCap)) {
      nextGStr = parentGroupStreamsCap;
      setGroupMaxStreams(String(nextGStr));
    }
    let nextGTx = gTxVal;
    if (
      parentGroupTranscodesCap !== null &&
      (nextGTx === 0 || nextGTx > parentGroupTranscodesCap)
    ) {
      nextGTx = parentGroupTranscodesCap;
      setGroupMaxTranscodes(String(nextGTx));
    }
    const nextUStrCap = minPositive(parentMemberStreamsBaseCap, nextGStr);
    if (nextUStrCap !== null && (uStrVal === 0 || uStrVal > nextUStrCap)) {
      setMaxStreams(String(nextUStrCap));
    }
    const nextUTxCap = minPositive(parentMemberTranscodesBaseCap, nextGTx);
    if (nextUTxCap !== null && (uTxVal === 0 || uTxVal > nextUTxCap)) {
      setMaxTranscodes(String(nextUTxCap));
    }
    if (parentProfilesCap !== null && (profVal === 0 || profVal > parentProfilesCap)) {
      setMaxProfiles(String(parentProfilesCap));
    }
    if (quality !== "__inherit__" && qualityRank(quality) > parentQualRank) {
      setQuality("__inherit__");
    }
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      toast.error(`${terms.subgroup_singular} name is required.`);
      return;
    }
    if (hasValidationErrors) {
      toast.error(errorMessages[0]);
      return;
    }
    const payload: SubBinInput = {
      name: trimmed,
      description: description.trim(),
      max_playback_quality: quality === "__inherit__" ? "" : quality,
      group_max_streams: gStrVal,
      group_max_transcodes: gTxVal,
      max_streams: uStrVal,
      max_transcodes: uTxVal,
      stream_priority: Math.max(0, Number.parseInt(streamPriority, 10) || 0),
      group_eviction_policy: evictionPolicy,
      group_evict_paused_first: evictPausedFirst,
      max_profiles: parentProfilesCap !== null ? Math.max(1, profVal) : profVal,
      transcode_allowed: transcodeAllowed && parentGroup.transcode_allowed,
      audio_transcode_allowed: audioTranscodeAllowed && parentGroup.audio_transcode_allowed,
      download_allowed: downloadAllowed && parentGroup.download_allowed,
      requests_allowed: requestsAllowed && parentGroup.requests_allowed,
    };

    setSaving(true);
    try {
      if (editingSubBin) {
        await api.updateSubBin(binId, editingSubBin.id, payload);
        toast.success(`Updated ${terms.subgroup_singular} "${trimmed}".`);
      } else {
        await api.createSubBin(binId, payload);
        toast.success(`Created ${terms.subgroup_singular} "${trimmed}".`);
      }
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to save ${terms.subgroup_singular}.`));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {editingSubBin
              ? `Edit ${terms.subgroup_singular} — ${editingSubBin.name}`
              : `New ${terms.subgroup_singular}`}
          </DialogTitle>
          <DialogDescription>
            {terms.subgroup_plural} are nested Access Groups under <strong>{parentGroup.name}</strong>. Limits
            cannot exceed the parent {terms.group_singular} ceiling or the {terms.subgroup_singular}&apos;s own shared pool.
          </DialogDescription>
        </DialogHeader>

        {/* Parent ceiling reminder */}
        <div className="border-info/25 bg-info/10 text-info-label flex items-start gap-2.5 rounded-lg border px-3.5 py-2.5 text-xs">
          <Info className="mt-0.5 h-4 w-4 shrink-0" />
          <div>
            <strong>Parent {terms.group_singular} Max ({parentGroup.name}):</strong>{" "}
            {formatLimit(parentGroup.group_max_streams, "group streams")} ·{" "}
            {formatLimit(parentGroup.group_max_transcodes, "group transcodes")} ·{" "}
            {formatLimit(parentGroup.max_streams, "per-member streams")} ·{" "}
            {formatQuality(parentGroup.max_playback_quality)} max quality ·{" "}
            {formatLimit(parentGroup.max_profiles, "profiles")}
          </div>
        </div>

        {hasValidationErrors && (
          <div
            role="alert"
            className="border-destructive/35 bg-destructive/10 text-destructive flex flex-col gap-2 rounded-lg border px-3.5 py-2.5 text-xs sm:flex-row sm:items-start sm:justify-between"
          >
            <div className="flex items-start gap-2">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
              <ul className="space-y-0.5">
                {errorMessages.map((msg) => (
                  <li key={msg}>{msg}</li>
                ))}
              </ul>
            </div>
            <Button
              type="button"
              size="xs"
              variant="outline"
              className="border-destructive/40 text-destructive hover:bg-destructive/15 shrink-0 self-start"
              onClick={handleClampAll}
            >
              Clamp to Max
            </Button>
          </div>
        )}

        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-name">{terms.subgroup_singular} Name</Label>
              <Input
                id="sp-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. Guests, Standard, VIP Tier"
                required
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-quality">Max Playback Quality</Label>
              <Select value={quality} onValueChange={setQuality}>
                <SelectTrigger id="sp-quality" aria-invalid={Boolean(validationErrors.quality)}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {allowedQualityOptions.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value}>
                      {opt.value === "__inherit__"
                        ? `Inherit parent (${formatQuality(parentGroup.max_playback_quality)})`
                        : opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="sp-desc">Description</Label>
            <Textarea
              id="sp-desc"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder={`Optional description for this ${terms.subgroup_singular} tier.`}
              rows={2}
            />
          </div>

          <div className="grid gap-4 sm:grid-cols-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-gstr" className="text-xs">
                {terms.subgroup_singular} Streams
              </Label>
              <Input
                id="sp-gstr"
                type="number"
                min={parentGroupStreamsCap !== null ? 1 : 0}
                max={parentGroupStreamsCap ?? undefined}
                aria-invalid={Boolean(validationErrors.groupStreams)}
                value={groupMaxStreams}
                onChange={(e) => setGroupMaxStreams(e.target.value)}
              />
              <span className="text-muted-foreground text-[0.6875rem] tabular-nums">
                {parentGroupStreamsCap !== null
                  ? `Max: ${parentGroupStreamsCap}`
                  : "0 = unlimited"}
              </span>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-gtx" className="text-xs">
                {terms.subgroup_singular} Transcodes
              </Label>
              <Input
                id="sp-gtx"
                type="number"
                min={parentGroupTranscodesCap !== null ? 1 : 0}
                max={parentGroupTranscodesCap ?? undefined}
                aria-invalid={Boolean(validationErrors.groupTranscodes)}
                value={groupMaxTranscodes}
                onChange={(e) => setGroupMaxTranscodes(e.target.value)}
              />
              <span className="text-muted-foreground text-[0.6875rem] tabular-nums">
                {parentGroupTranscodesCap !== null
                  ? `Max: ${parentGroupTranscodesCap}`
                  : "0 = unlimited"}
              </span>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-ustr" className="text-xs">
                Per-Member Streams
              </Label>
              <Input
                id="sp-ustr"
                type="number"
                min={memberStreamsCap !== null ? 1 : 0}
                max={memberStreamsCap ?? undefined}
                aria-invalid={Boolean(validationErrors.memberStreams)}
                value={maxStreams}
                onChange={(e) => setMaxStreams(e.target.value)}
              />
              <span className="text-muted-foreground text-[0.6875rem] tabular-nums">
                {memberStreamsCap !== null ? `Max: ${memberStreamsCap}` : "0 = unlimited"}
              </span>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-utx" className="text-xs">
                Per-Member Transcodes
              </Label>
              <Input
                id="sp-utx"
                type="number"
                min={memberTranscodesCap !== null ? 1 : 0}
                max={memberTranscodesCap ?? undefined}
                aria-invalid={Boolean(validationErrors.memberTranscodes)}
                value={maxTranscodes}
                onChange={(e) => setMaxTranscodes(e.target.value)}
              />
              <span className="text-muted-foreground text-[0.6875rem] tabular-nums">
                {memberTranscodesCap !== null
                  ? `Max: ${memberTranscodesCap}`
                  : "0 = unlimited"}
              </span>
            </div>
          </div>

          <div className="grid gap-4 sm:grid-cols-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-prio" className="text-xs">
                VIP Stream Priority
              </Label>
              <Input
                id="sp-prio"
                type="number"
                min={0}
                max={1000}
                value={streamPriority}
                onChange={(e) => setStreamPriority(e.target.value)}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-evict" className="text-xs">
                Eviction Policy
              </Label>
              <Select value={evictionPolicy} onValueChange={setEvictionPolicy}>
                <SelectTrigger id="sp-evict">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {EVICTION_OPTIONS.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value}>
                      {opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="sp-prof" className="text-xs">
                Max Profiles
              </Label>
              <Input
                id="sp-prof"
                type="number"
                min={parentProfilesCap !== null ? 1 : 0}
                max={parentProfilesCap ?? undefined}
                aria-invalid={Boolean(validationErrors.profiles)}
                value={maxProfiles}
                onChange={(e) => setMaxProfiles(e.target.value)}
              />
              <span className="text-muted-foreground text-[0.6875rem] tabular-nums">
                {parentProfilesCap !== null ? `Max: ${parentProfilesCap}` : "0 = unlimited"}
              </span>
            </div>
          </div>

          <div className="border-border bg-card/40 grid gap-3 rounded-lg border p-3.5 sm:grid-cols-2">
            <SwitchRow
              id="sp-tx"
              label="Video Transcoding"
              checked={transcodeAllowed && parentGroup.transcode_allowed}
              disabled={!parentGroup.transcode_allowed}
              onCheckedChange={setTranscodeAllowed}
            />
            <SwitchRow
              id="sp-atx"
              label="Audio Transcoding"
              checked={audioTranscodeAllowed && parentGroup.audio_transcode_allowed}
              disabled={!parentGroup.audio_transcode_allowed}
              onCheckedChange={setAudioTranscodeAllowed}
            />
            <SwitchRow
              id="sp-dl"
              label="Offline Downloads"
              checked={downloadAllowed && parentGroup.download_allowed}
              disabled={!parentGroup.download_allowed}
              onCheckedChange={setDownloadAllowed}
            />
            <SwitchRow
              id="sp-req"
              label="Media Requests"
              checked={requestsAllowed && parentGroup.requests_allowed}
              disabled={!parentGroup.requests_allowed}
              onCheckedChange={setRequestsAllowed}
            />
            <SwitchRow
              id="sp-paused"
              label="Evict Paused Streams First"
              checked={evictPausedFirst}
              onCheckedChange={setEvictPausedFirst}
            />
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving || hasValidationErrors}>
              {saving
                ? "Saving..."
                : editingSubBin
                  ? `Save ${terms.subgroup_singular}`
                  : `Create ${terms.subgroup_singular}`}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function SwitchRow({
  id,
  label,
  checked,
  disabled,
  onCheckedChange,
}: {
  id: string;
  label: string;
  checked: boolean;
  disabled?: boolean;
  onCheckedChange: (checked: boolean) => void;
}) {
  return (
    <div className="flex items-center gap-2.5">
      <Switch
        id={id}
        checked={checked}
        disabled={disabled}
        onCheckedChange={onCheckedChange}
        className="shrink-0"
      />
      <Label htmlFor={id} className="cursor-pointer text-xs font-medium">
        {label}
      </Label>
    </div>
  );
}
