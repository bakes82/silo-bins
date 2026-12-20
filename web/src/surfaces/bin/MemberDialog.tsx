import { CalendarClock, RotateCcw, StickyNote } from "lucide-react";
import { useEffect, useRef, useState } from "react";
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
import {
  formatDateTime,
  formatExpiryRelative,
  formatQuality,
  normalizeQualityValue,
} from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  AccessGroup,
  MemberCreateInput,
  MemberUpdateInput,
  BinMemberView,
} from "@/types";

interface MemberDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  parentGroup: AccessGroup;
  subGroups: AccessGroup[];
  editingMember: BinMemberView | null;
  onSaved: () => Promise<void> | void;
}

const QUALITY_OPTIONS = [
  { value: "__inherit__", label: "Inherit group default" },
  { value: "4k", label: "4K (2160p)" },
  { value: "1440p", label: "1440p" },
  { value: "1080p", label: "1080p" },
  { value: "720p", label: "720p" },
  { value: "480p", label: "480p" },
];

type ExpiryPresetKey = "none" | "24h" | "3d" | "7d" | "30d" | "custom";

const EXPIRY_QUICK_BUTTONS: ReadonlyArray<{
  key: Exclude<ExpiryPresetKey, "custom">;
  label: string;
  hours: number;
}> = [
  { key: "none", label: "No Expiry", hours: 0 },
  { key: "24h", label: "24 Hours", hours: 24 },
  { key: "3d", label: "3 Days", hours: 72 },
  { key: "7d", label: "7 Days", hours: 168 },
  { key: "30d", label: "30 Days", hours: 720 },
];

function toLocalDateInputValue(iso: string | null | undefined): string {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const year = d.getFullYear();
  const month = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${year}-${month}-${day}`;
}

function fromLocalDateInputValue(ymd: string): string | null {
  if (!ymd.trim()) return null;
  const d = new Date(`${ymd}T23:59:59`);
  if (Number.isNaN(d.getTime())) return null;
  return d.toISOString();
}

function resolvePermissionSubmit(
  orig: boolean | null,
  current: boolean,
  touched: boolean,
  groupAllowed: boolean,
  parentAllowed: boolean,
): boolean | null {
  const cap = groupAllowed && parentAllowed;
  const effectiveVal = orig === null && !touched ? cap : current && cap;

  if (orig === null) {
    // Originally inheriting (or new member): continue inheriting unless explicitly toggled away from selectedGroup
    if (!touched || effectiveVal === groupAllowed) {
      return null;
    }
    return false;
  }

  // Never submit true when selectedGroup or parentGroup disallows it
  if (!cap) {
    return false;
  }
  if (!touched) {
    return orig;
  }
  return effectiveVal;
}

export function MemberDialog({
  open,
  onOpenChange,
  binId,
  parentGroup,
  subGroups,
  editingMember,
  onSaved,
}: MemberDialogProps) {
  const { terms } = useTerms();
  const [username, setUsername] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [requirePasswordChange, setRequirePasswordChange] = useState(true);
  const [defaultProfileName, setDefaultProfileName] = useState("");
  const [enabled, setEnabled] = useState(true);

  const [accessGroupId, setAccessGroupId] = useState(parentGroup.id);
  const [maxStreams, setMaxStreams] = useState("");
  const [maxTranscodes, setMaxTranscodes] = useState("");
  const [streamPriority, setStreamPriority] = useState("");
  const [maxProfiles, setMaxProfiles] = useState("");
  const [maxQuality, setMaxQuality] = useState("__inherit__");
  const [transcodeAllowed, setTranscodeAllowed] = useState(true);
  const [downloadAllowed, setDownloadAllowed] = useState(false);
  const [requestsAllowed, setRequestsAllowed] = useState(true);
  const [transcodeTouched, setTranscodeTouched] = useState(false);
  const [downloadTouched, setDownloadTouched] = useState(false);
  const [requestsTouched, setRequestsTouched] = useState(false);

  // Guest expiration & manager notes (non-manager members or new members)
  const [expiresAtIso, setExpiresAtIso] = useState<string | null>(null);
  const [expiryDateInput, setExpiryDateInput] = useState("");
  const [expiryPreset, setExpiryPreset] = useState<ExpiryPresetKey>("none");
  const [expiryAction, setExpiryAction] = useState<"disable" | "delete">("disable");
  const [memberNote, setMemberNote] = useState("");

  const [saving, setSaving] = useState(false);
  const prevOpenRef = useRef(false);
  const prevEditIdRef = useRef<string | null>(null);

  const showAccessAndNotes = !editingMember || !editingMember.is_manager;
  const allGroups = [parentGroup, ...subGroups];
  const selectedGroup = allGroups.find((g) => g.id === accessGroupId) ?? parentGroup;

  const canTranscode = selectedGroup.transcode_allowed && parentGroup.transcode_allowed;
  const canDownload = selectedGroup.download_allowed && parentGroup.download_allowed;
  const canRequests = selectedGroup.requests_allowed && parentGroup.requests_allowed;

  const origTranscode = editingMember ? editingMember.transcode_allowed : null;
  const origDownload = editingMember ? editingMember.download_allowed : null;
  const origRequests = editingMember ? editingMember.requests_allowed : null;

  const effectiveTranscodeChecked =
    origTranscode === null && !transcodeTouched
      ? canTranscode
      : transcodeAllowed && canTranscode;
  const effectiveDownloadChecked =
    origDownload === null && !downloadTouched
      ? canDownload
      : downloadAllowed && canDownload;
  const effectiveRequestsChecked =
    origRequests === null && !requestsTouched
      ? canRequests
      : requestsAllowed && canRequests;

  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    const prevEditId = prevEditIdRef.current;
    const currentEditId = editingMember?.id ?? null;
    prevOpenRef.current = open;
    prevEditIdRef.current = open ? currentEditId : null;

    if (!open) return;
    if (wasOpen && prevEditId === currentEditId) return;

    setTranscodeTouched(false);
    setDownloadTouched(false);
    setRequestsTouched(false);

    if (editingMember) {
      setUsername(editingMember.username);
      setEmail(editingMember.email || "");
      setPassword("");
      setEnabled(editingMember.enabled);
      setAccessGroupId(editingMember.access_group_id || parentGroup.id);
      // Only populate explicit per-member overrides; blank means "inherit from group / subgroup".
      setMaxStreams(
        editingMember.max_streams != null ? String(editingMember.max_streams) : "",
      );
      setMaxTranscodes(
        editingMember.max_transcodes != null ? String(editingMember.max_transcodes) : "",
      );
      setStreamPriority(
        editingMember.stream_priority != null ? String(editingMember.stream_priority) : "",
      );
      setMaxProfiles(
        editingMember.max_profiles != null ? String(editingMember.max_profiles) : "",
      );
      const normQ = normalizeQualityValue(editingMember.max_playback_quality);
      setMaxQuality(
        normQ && normQ !== "original" && QUALITY_OPTIONS.some((o) => o.value === normQ)
          ? normQ
          : "__inherit__",
      );
      setTranscodeAllowed(
        editingMember.transcode_allowed ?? editingMember.effective_policy.transcode_allowed,
      );
      setDownloadAllowed(
        editingMember.download_allowed ?? editingMember.effective_policy.download_allowed,
      );
      setRequestsAllowed(
        editingMember.requests_allowed ?? editingMember.effective_policy.requests_allowed,
      );
      if (editingMember.expires_at) {
        setExpiresAtIso(editingMember.expires_at);
        setExpiryDateInput(toLocalDateInputValue(editingMember.expires_at));
        setExpiryPreset("custom");
      } else {
        setExpiresAtIso(null);
        setExpiryDateInput("");
        setExpiryPreset("none");
      }
      setExpiryAction(editingMember.expiry_action === "delete" ? "delete" : "disable");
      setMemberNote(editingMember.member_note ?? "");
    } else {
      setUsername("");
      setEmail("");
      setPassword("");
      setRequirePasswordChange(true);
      setDefaultProfileName("");
      setEnabled(true);
      setAccessGroupId(parentGroup.id);
      // Leave overrides blank by default so new members inherit the chosen Group / subgroup policy.
      setMaxStreams("");
      setMaxTranscodes("");
      setStreamPriority("");
      setMaxProfiles("");
      setMaxQuality("__inherit__");
      setTranscodeAllowed(parentGroup.transcode_allowed);
      setDownloadAllowed(parentGroup.download_allowed);
      setRequestsAllowed(parentGroup.requests_allowed);
      setExpiresAtIso(null);
      setExpiryDateInput("");
      setExpiryPreset("none");
      setExpiryAction("disable");
      setMemberNote("");
    }
  }, [open, editingMember, parentGroup]);

  function parseOptionalInt(raw: string): number | null {
    const trimmed = raw.trim();
    if (!trimmed) return null;
    const n = Number.parseInt(trimmed, 10);
    return Number.isNaN(n) ? null : Math.max(0, n);
  }

  const hasAnyOverride =
    maxStreams.trim() !== "" ||
    maxTranscodes.trim() !== "" ||
    streamPriority.trim() !== "" ||
    maxProfiles.trim() !== "" ||
    maxQuality !== "__inherit__";

  function resetAllOverrides() {
    setMaxStreams("");
    setMaxTranscodes("");
    setStreamPriority("");
    setMaxProfiles("");
    setMaxQuality("__inherit__");
  }

  function applyExpiryPreset(key: Exclude<ExpiryPresetKey, "custom">, hours: number) {
    setExpiryPreset(key);
    if (key === "none" || hours <= 0) {
      setExpiresAtIso(null);
      setExpiryDateInput("");
      return;
    }
    const target = new Date(Date.now() + hours * 3600_000);
    const iso = target.toISOString();
    setExpiresAtIso(iso);
    setExpiryDateInput(toLocalDateInputValue(iso));
  }

  function handleCustomDateChange(val: string) {
    setExpiryDateInput(val);
    if (!val.trim()) {
      setExpiresAtIso(null);
      setExpiryPreset("none");
    } else {
      setExpiresAtIso(fromLocalDateInputValue(val));
      setExpiryPreset("custom");
    }
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const gid = Number(accessGroupId);
    const parsedStreams = parseOptionalInt(maxStreams);
    const parsedTranscodes = parseOptionalInt(maxTranscodes);
    const parsedPriority = parseOptionalInt(streamPriority);
    const parsedProfiles = parseOptionalInt(maxProfiles);
    const qualityVal = maxQuality === "__inherit__" ? null : maxQuality;
    const submitTranscode = resolvePermissionSubmit(
      origTranscode,
      transcodeAllowed,
      transcodeTouched,
      selectedGroup.transcode_allowed,
      parentGroup.transcode_allowed,
    );
    const submitDownload = resolvePermissionSubmit(
      origDownload,
      downloadAllowed,
      downloadTouched,
      selectedGroup.download_allowed,
      parentGroup.download_allowed,
    );
    const submitRequests = resolvePermissionSubmit(
      origRequests,
      requestsAllowed,
      requestsTouched,
      selectedGroup.requests_allowed,
      parentGroup.requests_allowed,
    );

    setSaving(true);
    try {
      if (editingMember) {
        if (password.trim() && password.length < 8) {
          toast.error("New password must be at least 8 characters.");
          setSaving(false);
          return;
        }
        const trimmedNote = memberNote.trim();
        const payload: MemberUpdateInput = {
          access_group_id: gid,
          enabled,
          max_streams: parsedStreams,
          max_transcodes: parsedTranscodes,
          stream_priority: parsedPriority,
          max_profiles: parsedProfiles,
          max_playback_quality: qualityVal,
          transcode_allowed: submitTranscode,
          download_allowed: submitDownload,
          requests_allowed: submitRequests,
          member_note: trimmedNote,
          ...(showAccessAndNotes
            ? {
                expires_at: expiresAtIso,
                ...(expiresAtIso ? { expiry_action: expiryAction } : {}),
              }
            : {}),
        };
        if (password.trim()) {
          payload.password = password;
        }
        await api.updateMember(binId, editingMember.id, payload);
        toast.success(`Updated member "${editingMember.username}".`);
      } else {
        if (!username.trim() || !email.trim() || password.length < 8) {
          toast.error("Username, email, and a password of at least 8 characters are required.");
          setSaving(false);
          return;
        }
        const trimmedNote = memberNote.trim();
        const payload: MemberCreateInput = {
          username: username.trim(),
          email: email.trim(),
          password,
          require_password_change: requirePasswordChange,
          default_profile_name: defaultProfileName.trim() || username.trim(),
          access_group_id: gid,
          max_streams: parsedStreams,
          max_transcodes: parsedTranscodes,
          stream_priority: parsedPriority,
          max_profiles: parsedProfiles,
          max_playback_quality: qualityVal,
          transcode_allowed: submitTranscode,
          download_allowed: submitDownload,
          requests_allowed: submitRequests,
          ...(expiresAtIso ? { expires_at: expiresAtIso, expiry_action: expiryAction } : {}),
          ...(trimmedNote ? { member_note: trimmedNote } : {}),
        };
        await api.createMember(binId, payload);
        toast.success(`Added member "${username.trim()}" to ${terms.group_singular}.`);
      }
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save member."));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {editingMember
              ? `Edit Member — ${editingMember.username}`
              : `Add ${terms.group_singular} Member`}
          </DialogTitle>
          <DialogDescription>
            {editingMember
              ? `Adjust ${terms.subgroup_singular} assignment, optional per-member overrides, and permissions. Leave any override blank to inherit from the selected Group or ${terms.subgroup_singular}.`
              : `Create a new Silo account inside this ${terms.group_singular}. Leave optional overrides blank to inherit from the selected Group or ${terms.subgroup_singular}.`}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="space-y-4">
          {!editingMember ? (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor="mem-user">Username</Label>
                  <Input
                    id="mem-user"
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    placeholder="alex"
                    required
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="mem-email">Email</Label>
                  <Input
                    id="mem-email"
                    type="email"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    placeholder="alex@example.com"
                    required
                  />
                </div>
              </div>
              <div className="grid gap-4 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label htmlFor="mem-pass">Initial Password</Label>
                  <Input
                    id="mem-pass"
                    type="password"
                    minLength={8}
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder="At least 8 characters"
                    required
                  />
                </div>
                <div className="space-y-1.5">
                  <Label htmlFor="mem-prof-name">Default Profile Name</Label>
                  <Input
                    id="mem-prof-name"
                    value={defaultProfileName}
                    onChange={(e) => setDefaultProfileName(e.target.value)}
                    placeholder="Defaults to username"
                  />
                </div>
              </div>
              <div className="flex items-center gap-2.5 rounded-lg border border-border bg-card/40 px-3.5 py-2.5">
                <Switch
                  id="mem-req-pw"
                  checked={requirePasswordChange}
                  onCheckedChange={setRequirePasswordChange}
                />
                <Label htmlFor="mem-req-pw" className="cursor-pointer text-xs font-medium">
                  Require password change on first sign-in
                </Label>
              </div>
            </>
          ) : (
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="flex items-start gap-2.5 rounded-lg border border-border bg-card/40 px-3.5 py-2.5">
                <Switch
                  id="mem-enabled"
                  checked={enabled}
                  onCheckedChange={setEnabled}
                  className="mt-0.5 shrink-0"
                />
                <div>
                  <Label htmlFor="mem-enabled" className="cursor-pointer text-xs font-medium">
                    Account Enabled
                  </Label>
                  <p className="text-muted-foreground text-[0.7rem]">
                    Disable to suspend access without deleting the account.
                  </p>
                </div>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="mem-reset-pw">Reset Password (optional)</Label>
                <Input
                  id="mem-reset-pw"
                  type="password"
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  placeholder="Leave blank to keep current"
                />
              </div>
            </div>
          )}

          {/* Group / Subgroup & Quality */}
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="mem-group">Group / {terms.subgroup_singular}</Label>
              <Select value={accessGroupId} onValueChange={setAccessGroupId}>
                <SelectTrigger id="mem-group">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value={parentGroup.id}>
                    {parentGroup.name} (Parent {terms.group_singular} · P{parentGroup.stream_priority})
                  </SelectItem>
                  {subGroups.map((sg) => (
                    <SelectItem key={sg.id} value={sg.id}>
                      {sg.name} ({terms.subgroup_singular} · P{sg.stream_priority})
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between gap-2">
                <Label htmlFor="mem-quality">Max Playback Quality</Label>
                {maxQuality !== "__inherit__" && (
                  <button
                    type="button"
                    onClick={() => setMaxQuality("__inherit__")}
                    className="text-primary hover:underline text-[0.7rem] font-medium"
                  >
                    Use default
                  </button>
                )}
              </div>
              <Select value={maxQuality} onValueChange={setMaxQuality}>
                <SelectTrigger id="mem-quality">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {QUALITY_OPTIONS.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value}>
                      {opt.value === "__inherit__"
                        ? `Inherit group default (${formatQuality(selectedGroup.max_playback_quality)})`
                        : opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>

          {/* Quotas & VIP override */}
          <div className="space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Label className="text-xs font-semibold tracking-wide text-muted-foreground uppercase">
                Per-Member Overrides (blank inherits {selectedGroup.name})
              </Label>
              {hasAnyOverride && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  className="h-6 px-2 text-xs"
                  onClick={resetAllOverrides}
                >
                  <RotateCcw className="h-3 w-3" />
                  Reset all to group default
                </Button>
              )}
            </div>

            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <Label htmlFor="mem-str" className="text-xs">
                    Max Streams
                  </Label>
                  {maxStreams.trim() !== "" && (
                    <button
                      type="button"
                      onClick={() => setMaxStreams("")}
                      className="text-primary hover:underline text-[0.7rem] font-medium"
                    >
                      Use default
                    </button>
                  )}
                </div>
                <Input
                  id="mem-str"
                  type="number"
                  min={0}
                  value={maxStreams}
                  onChange={(e) => setMaxStreams(e.target.value)}
                  placeholder={`Default (${selectedGroup.max_streams > 0 ? selectedGroup.max_streams : "Unlimited"})`}
                />
                <p className="text-muted-foreground text-[0.7rem]">
                  {maxStreams.trim() === ""
                    ? `Inherits ${selectedGroup.name} (${selectedGroup.max_streams > 0 ? selectedGroup.max_streams : "Unlimited"})`
                    : `Custom override (group default: ${selectedGroup.max_streams > 0 ? selectedGroup.max_streams : "Unlimited"})`}
                </p>
              </div>

              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <Label htmlFor="mem-tx" className="text-xs">
                    Max Transcodes
                  </Label>
                  {maxTranscodes.trim() !== "" && (
                    <button
                      type="button"
                      onClick={() => setMaxTranscodes("")}
                      className="text-primary hover:underline text-[0.7rem] font-medium"
                    >
                      Use default
                    </button>
                  )}
                </div>
                <Input
                  id="mem-tx"
                  type="number"
                  min={0}
                  value={maxTranscodes}
                  onChange={(e) => setMaxTranscodes(e.target.value)}
                  placeholder={`Default (${selectedGroup.max_transcodes > 0 ? selectedGroup.max_transcodes : "Unlimited"})`}
                />
                <p className="text-muted-foreground text-[0.7rem]">
                  {maxTranscodes.trim() === ""
                    ? `Inherits ${selectedGroup.name} (${selectedGroup.max_transcodes > 0 ? selectedGroup.max_transcodes : "Unlimited"})`
                    : `Custom override (group default: ${selectedGroup.max_transcodes > 0 ? selectedGroup.max_transcodes : "Unlimited"})`}
                </p>
              </div>

              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <Label htmlFor="mem-vip" className="text-xs">
                    VIP Priority
                  </Label>
                  {streamPriority.trim() !== "" && (
                    <button
                      type="button"
                      onClick={() => setStreamPriority("")}
                      className="text-primary hover:underline text-[0.7rem] font-medium"
                    >
                      Use default (P{selectedGroup.stream_priority})
                    </button>
                  )}
                </div>
                <Input
                  id="mem-vip"
                  type="number"
                  min={0}
                  max={1000}
                  value={streamPriority}
                  onChange={(e) => setStreamPriority(e.target.value)}
                  placeholder={`Default (P${selectedGroup.stream_priority})`}
                />
                <p className="text-muted-foreground text-[0.7rem]">
                  {streamPriority.trim() === ""
                    ? `Inherits ${selectedGroup.name} default (P${selectedGroup.stream_priority})`
                    : `Custom override (group default: P${selectedGroup.stream_priority})`}
                </p>
              </div>

              <div className="space-y-1.5">
                <div className="flex items-center justify-between gap-2">
                  <Label htmlFor="mem-profs" className="text-xs">
                    Max Profiles
                  </Label>
                  {maxProfiles.trim() !== "" && (
                    <button
                      type="button"
                      onClick={() => setMaxProfiles("")}
                      className="text-primary hover:underline text-[0.7rem] font-medium"
                    >
                      Use default
                    </button>
                  )}
                </div>
                <Input
                  id="mem-profs"
                  type="number"
                  min={1}
                  value={maxProfiles}
                  onChange={(e) => setMaxProfiles(e.target.value)}
                  placeholder={`Default (${selectedGroup.max_profiles || 1})`}
                />
                <p className="text-muted-foreground text-[0.7rem]">
                  {maxProfiles.trim() === ""
                    ? `Inherits ${selectedGroup.name} (${selectedGroup.max_profiles || 1})`
                    : `Custom override (group default: ${selectedGroup.max_profiles || 1})`}
                </p>
              </div>
            </div>
          </div>

          {/* Permissions — switches on the left, directly beside each label */}
          <div className="border-border bg-card/40 grid gap-3 rounded-lg border p-3.5 sm:grid-cols-3">
            <div className="flex items-center gap-2.5">
              <Switch
                id="mem-perm-tx"
                checked={effectiveTranscodeChecked}
                disabled={!canTranscode}
                onCheckedChange={(checked) => {
                  setTranscodeAllowed(checked);
                  setTranscodeTouched(true);
                }}
              />
              <Label htmlFor="mem-perm-tx" className="cursor-pointer text-xs font-medium">
                Transcoding
              </Label>
            </div>
            <div className="flex items-center gap-2.5">
              <Switch
                id="mem-perm-dl"
                checked={effectiveDownloadChecked}
                disabled={!canDownload}
                onCheckedChange={(checked) => {
                  setDownloadAllowed(checked);
                  setDownloadTouched(true);
                }}
              />
              <Label htmlFor="mem-perm-dl" className="cursor-pointer text-xs font-medium">
                Downloads
              </Label>
            </div>
            <div className="flex items-center gap-2.5">
              <Switch
                id="mem-perm-req"
                checked={effectiveRequestsChecked}
                disabled={!canRequests}
                onCheckedChange={(checked) => {
                  setRequestsAllowed(checked);
                  setRequestsTouched(true);
                }}
              />
              <Label htmlFor="mem-perm-req" className="cursor-pointer text-xs font-medium">
                Requests
              </Label>
            </div>
          </div>

          {/* Account Access & Notes (non-manager members or new members) */}
          {showAccessAndNotes && (
            <div className="border-border bg-surface/40 space-y-3.5 rounded-xl border p-4">
              <div className="flex items-center gap-1.5 text-xs font-semibold tracking-wide text-muted-foreground uppercase">
                <CalendarClock className="h-3.5 w-3.5" />
                Account Access &amp; Notes
              </div>

              <div className="space-y-2">
                <Label className="text-xs">Guest Expiration</Label>
                <div className="flex flex-wrap gap-1.5">
                  {EXPIRY_QUICK_BUTTONS.map((btn) => {
                    const active = expiryPreset === btn.key;
                    return (
                      <button
                        key={btn.key}
                        type="button"
                        aria-pressed={active}
                        onClick={() => applyExpiryPreset(btn.key, btn.hours)}
                        className={cn(
                          "rounded-md border px-2.5 py-1.5 text-xs font-medium transition-colors",
                          active
                            ? "border-primary bg-primary text-primary-foreground"
                            : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                        )}
                      >
                        {btn.label}
                      </button>
                    );
                  })}
                </div>
              </div>

              <div className="grid gap-4 sm:grid-cols-2">
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="mem-expiry-date" className="text-xs">
                    Custom Expiry Date
                  </Label>
                  <Input
                    id="mem-expiry-date"
                    type="date"
                    value={expiryDateInput}
                    onChange={(e) => handleCustomDateChange(e.target.value)}
                  />
                  {expiresAtIso ? (
                    <p className="text-muted-foreground text-[0.7rem]">
                      Expires {formatDateTime(expiresAtIso)} ({formatExpiryRelative(expiresAtIso)})
                    </p>
                  ) : (
                    <p className="text-muted-foreground text-[0.7rem]">
                      No automatic expiration set.
                    </p>
                  )}
                </div>

                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="mem-expiry-action" className="text-xs">
                    When Expired
                  </Label>
                  <Select
                    value={expiryAction}
                    disabled={!expiresAtIso}
                    onValueChange={(v) => setExpiryAction(v as "disable" | "delete")}
                  >
                    <SelectTrigger id="mem-expiry-action">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="disable">Disable account</SelectItem>
                      <SelectItem value="delete">Delete account</SelectItem>
                    </SelectContent>
                  </Select>
                  <p className="text-muted-foreground text-[0.7rem]">
                    {expiryAction === "delete"
                      ? "Account and watch history will be permanently removed."
                      : "Account will be suspended and can be re-enabled anytime."}
                  </p>
                </div>
              </div>
            </div>
          )}

          <div className="border-border bg-surface/40 flex flex-col gap-1.5 rounded-xl border p-4">
            <Label htmlFor="mem-note" className="flex items-center gap-1.5 text-xs">
              <StickyNote className="text-muted-foreground h-3.5 w-3.5" />
              Manager Note (optional)
            </Label>
            <Input
              id="mem-note"
              value={memberNote}
              maxLength={500}
              onChange={(e) => setMemberNote(e.target.value)}
              placeholder="e.g. Office Apple TV 4K · prefers direct play"
            />
            <p className="text-muted-foreground text-[0.7rem]">
              Private note visible only to {terms.manager_role}s and server administrators.
            </p>
          </div>

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving}>
              {saving ? "Saving..." : editingMember ? "Save Member" : "Add Member"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
