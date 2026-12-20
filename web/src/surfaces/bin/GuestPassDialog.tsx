import {
  Check,
  Clock,
  Copy,
  Printer,
  QrCode,
  ShieldCheck,
  Sparkles,
  Trash2,
  UserX,
} from "lucide-react";
import QRCode from "qrcode";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { Badge } from "@/components/ui/badge";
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
import { formatDateTime, formatExpiryRelative } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type { GuestPassResult, BinOverview } from "@/types";

interface GuestPassDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  overview: BinOverview;
  onCreated?: () => Promise<void> | void;
}

const DURATION_PRESETS: ReadonlyArray<{ hours: number; label: string }> = [
  { hours: 24, label: "24h" },
  { hours: 48, label: "48h" },
  { hours: 72, label: "72h" },
  { hours: 168, label: "7d" },
];

function escapeHtml(raw: string): string {
  return raw
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

export function GuestPassDialog({
  open,
  onOpenChange,
  overview,
  onCreated,
}: GuestPassDialogProps) {
  const { terms } = useTerms();
  const { bin, parent_group: parent } = overview;
  const subGroups = useMemo(() => overview.sub_groups ?? [], [overview.sub_groups]);
  const allGroups = useMemo(() => [parent, ...subGroups], [parent, subGroups]);
  const prevOpenRef = useRef(false);

  const [label, setLabel] = useState("Weekend Guest");
  const [username, setUsername] = useState("");
  const [accessGroupId, setAccessGroupId] = useState(parent.id);
  const [durationHours, setDurationHours] = useState("48");
  const [expiryAction, setExpiryAction] = useState<"delete" | "disable">("delete");
  const [maxStreams, setMaxStreams] = useState("");
  const [transcodeAllowed, setTranscodeAllowed] = useState<boolean>(parent.transcode_allowed);
  const [note, setNote] = useState("");

  const [creating, setCreating] = useState(false);
  const [result, setResult] = useState<GuestPassResult | null>(null);
  const [qrDataUrl, setQrDataUrl] = useState<string>("");
  const [copiedField, setCopiedField] = useState<string | null>(null);

  const selectedGroup = allGroups.find((g) => g.id === accessGroupId) ?? parent;
  const loginUrl = `${window.location.origin}/login`;

  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    prevOpenRef.current = open;
    if (!open || wasOpen) return;
    // Prefer a subgroup named "guest" if one exists, otherwise parent group
    const guestSub = subGroups.find((sg) => sg.name.toLowerCase().includes("guest"));
    const defaultGroup = guestSub ?? parent;
    setLabel("Weekend Guest");
    setUsername("");
    setAccessGroupId(defaultGroup.id);
    setDurationHours("48");
    setExpiryAction("delete");
    setMaxStreams("");
    setTranscodeAllowed(defaultGroup.transcode_allowed && parent.transcode_allowed);
    setNote("");
    setResult(null);
    setQrDataUrl("");
    setCopiedField(null);
  }, [open, parent, subGroups]);

  useEffect(() => {
    if (!result) return;
    let cancelled = false;
    QRCode.toDataURL(loginUrl, {
      width: 220,
      margin: 2,
      color: { dark: "#09090b", light: "#ffffff" },
    })
      .then((url) => {
        if (!cancelled) setQrDataUrl(url);
      })
      .catch(() => {
        if (!cancelled) setQrDataUrl("");
      });
    return () => {
      cancelled = true;
    };
  }, [result, loginUrl]);

  async function copyText(text: string, fieldKey: string, toastLabel: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedField(fieldKey);
      toast.success(`Copied ${toastLabel} to clipboard.`);
      window.setTimeout(() => {
        setCopiedField((cur) => (cur === fieldKey ? null : cur));
      }, 2000);
    } catch {
      toast.error("Could not access clipboard.");
    }
  }

  function buildPassDetailsText(pass: GuestPassResult): string {
    const cleanup =
      pass.expiry_action === "delete"
        ? "Account auto-deletes on expiry"
        : "Account auto-disables on expiry";
    return [
      `${bin.name} — Guest Pass (${pass.label})`,
      `Server: ${loginUrl}`,
      `Username: ${pass.username}`,
      `Password: ${pass.password}`,
      `Group: ${pass.sub_group_name || selectedGroup.name}`,
      `Expires: ${formatDateTime(pass.expires_at)} (${cleanup})`,
    ].join("\n");
  }

  function handlePrintPass(pass: GuestPassResult) {
    const printWin = window.open("", "_blank", "width=540,height=740");
    if (!printWin) {
      toast.error("Pop-up blocked — allow pop-ups for this site to print the pass.");
      return;
    }
    const cleanupLabel =
      pass.expiry_action === "delete"
        ? "Auto-deletes on expiration"
        : "Auto-disables on expiration";
    const qrHtml = qrDataUrl
      ? `<img src="${qrDataUrl}" alt="Silo login QR code" style="width:200px;height:200px;display:block;margin:0 auto;" />`
      : "";

    printWin.document.open();
    printWin.document.write(`<!doctype html>
<html>
<head>
  <meta charset="utf-8" />
  <title>${escapeHtml(pass.label)} — ${escapeHtml(bin.name)} Guest Pass</title>
  <style>
    * { box-sizing: border-box; }
    body {
      margin: 0;
      padding: 28px;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      color: #09090b;
      background: #ffffff;
    }
    .card {
      max-width: 440px;
      margin: 0 auto;
      border: 2px solid #18181b;
      border-radius: 16px;
      padding: 24px;
    }
    .eyebrow {
      font-size: 11px;
      font-weight: 700;
      letter-spacing: 0.14em;
      text-transform: uppercase;
      color: #52525b;
    }
    h1 {
      margin: 6px 0 4px;
      font-size: 22px;
      line-height: 1.2;
    }
    .sub {
      margin: 0 0 18px;
      font-size: 13px;
      color: #52525b;
    }
    .qr-box {
      border: 1px solid #e4e4e7;
      border-radius: 12px;
      padding: 14px;
      text-align: center;
      margin-bottom: 18px;
    }
    .qr-caption {
      margin-top: 8px;
      font-size: 11px;
      color: #52525b;
    }
    .row {
      display: flex;
      justify-content: space-between;
      align-items: baseline;
      gap: 12px;
      padding: 8px 0;
      border-bottom: 1px solid #e4e4e7;
      font-size: 13px;
    }
    .row:last-of-type { border-bottom: none; }
    .k { color: #52525b; font-weight: 500; }
    .v { font-weight: 700; text-align: right; word-break: break-all; }
    .mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 14px; }
    .footer {
      margin-top: 16px;
      padding-top: 12px;
      border-top: 1px dashed #d4d4d8;
      font-size: 12px;
      color: #52525b;
      text-align: center;
    }
    @media print {
      body { padding: 0; }
      .card { border-width: 1.5px; }
    }
  </style>
</head>
<body>
  <div class="card">
    <div class="eyebrow">${escapeHtml(bin.name)} · Silo Guest Pass</div>
    <h1>${escapeHtml(pass.label)}</h1>
    <p class="sub">Scan the QR code on your phone or TV to open Silo, then sign in below.</p>
    <div class="qr-box">
      ${qrHtml}
      <div class="qr-caption">${escapeHtml(loginUrl)}</div>
    </div>
    <div class="row"><span class="k">Server URL</span><span class="v mono">${escapeHtml(loginUrl)}</span></div>
    <div class="row"><span class="k">Username</span><span class="v mono">${escapeHtml(pass.username)}</span></div>
    <div class="row"><span class="k">Password</span><span class="v mono">${escapeHtml(pass.password)}</span></div>
    <div class="row"><span class="k">Group</span><span class="v">${escapeHtml(pass.sub_group_name || selectedGroup.name)}</span></div>
    <div class="row"><span class="k">Expires</span><span class="v">${escapeHtml(formatDateTime(pass.expires_at))}</span></div>
    <div class="footer">${escapeHtml(cleanupLabel)}</div>
  </div>
  <script>
    window.addEventListener("load", function() {
      setTimeout(function() { window.print(); }, 150);
    });
  </script>
</body>
</html>`);
    printWin.document.close();
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const cleanLabel = label.trim();
    if (!cleanLabel) {
      toast.error("Enter a label for this guest pass.");
      return;
    }
    const hrs = Number.parseInt(durationHours, 10);
    if (!Number.isFinite(hrs) || hrs < 1) {
      toast.error("Duration must be at least 1 hour.");
      return;
    }
    const parsedMaxStreams = maxStreams.trim() ? Number.parseInt(maxStreams.trim(), 10) : null;
    if (parsedMaxStreams !== null && (Number.isNaN(parsedMaxStreams) || parsedMaxStreams < 0)) {
      toast.error("Max streams must be a valid non-negative number.");
      return;
    }

    setCreating(true);
    try {
      const canTranscode = selectedGroup.transcode_allowed && parent.transcode_allowed;
      const res = await api.createGuestPass(bin.id, {
        label: cleanLabel,
        username: username.trim() || undefined,
        access_group_id: Number(accessGroupId),
        duration_hours: hrs,
        expiry_action: expiryAction,
        max_streams: parsedMaxStreams,
        transcode_allowed: canTranscode ? transcodeAllowed : false,
        note: note.trim() || undefined,
      });
      setResult(res);
      toast.success(`Created QR guest pass "${res.username}".`);
      await onCreated?.();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to create guest pass."));
    } finally {
      setCreating(false);
    }
  }

  const parsedHours = Number.parseInt(durationHours, 10) || 0;
  const canTranscode = selectedGroup.transcode_allowed && parent.transcode_allowed;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        {!result ? (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <QrCode className="text-primary h-5 w-5" />
                Instant QR {terms.guest_pass}
              </DialogTitle>
              <DialogDescription>
                Mint a temporary guest account with a strong random password, scannable login QR
                code, and automatic expiration cleanup.
              </DialogDescription>
            </DialogHeader>

            <form onSubmit={handleSubmit} className="flex flex-col gap-4">
              <div className="grid gap-4 sm:grid-cols-2">
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="gp-label">Pass Label</Label>
                  <Input
                    id="gp-label"
                    value={label}
                    onChange={(e) => setLabel(e.target.value)}
                    placeholder="Weekend Guest"
                    maxLength={80}
                    required
                  />
                </div>

                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="gp-group">{terms.subgroup_singular} / Access Group</Label>
                  <Select
                    value={accessGroupId}
                    onValueChange={(nextId) => {
                      setAccessGroupId(nextId);
                      const grp = allGroups.find((g) => g.id === nextId) ?? parent;
                      setTranscodeAllowed(grp.transcode_allowed && parent.transcode_allowed);
                    }}
                  >
                    <SelectTrigger id="gp-group">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={parent.id}>
                        {parent.name} (Parent {terms.group_singular})
                      </SelectItem>
                      {subGroups.map((sg) => (
                        <SelectItem key={sg.id} value={sg.id}>
                          {sg.name} ({terms.subgroup_singular})
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>

              <div className="space-y-2">
                <Label htmlFor="gp-hours">Duration</Label>
                <div className="flex flex-wrap items-center gap-1.5">
                  {DURATION_PRESETS.map((preset) => {
                    const active = parsedHours === preset.hours;
                    return (
                      <button
                        key={preset.hours}
                        type="button"
                        aria-pressed={active}
                        onClick={() => setDurationHours(String(preset.hours))}
                        className={cn(
                          "rounded-md border px-3 py-1.5 text-xs font-medium transition-colors",
                          active
                            ? "border-primary bg-primary text-primary-foreground"
                            : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                        )}
                      >
                        {preset.label}
                      </button>
                    );
                  })}
                  <div className="ms-auto flex items-center gap-1.5">
                    <Input
                      id="gp-hours"
                      type="number"
                      min={1}
                      max={2160}
                      value={durationHours}
                      onChange={(e) => setDurationHours(e.target.value)}
                      className="h-8 w-24 text-xs tabular-nums"
                    />
                    <span className="text-muted-foreground text-xs">hours</span>
                  </div>
                </div>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="gp-expiry-action">When Pass Expires</Label>
                <Select
                  value={expiryAction}
                  onValueChange={(v) => setExpiryAction(v as "delete" | "disable")}
                >
                  <SelectTrigger id="gp-expiry-action">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="delete">
                      Auto-Delete Account (clean seat recovery)
                    </SelectItem>
                    <SelectItem value="disable">
                      Auto-Disable Account (keep history for re-use)
                    </SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className="grid gap-4 sm:grid-cols-2">
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="gp-username">Custom Username (optional)</Label>
                  <Input
                    id="gp-username"
                    value={username}
                    onChange={(e) => setUsername(e.target.value)}
                    placeholder="Auto-generated if blank"
                  />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="gp-streams">Max Streams (optional)</Label>
                  <Input
                    id="gp-streams"
                    type="number"
                    min={0}
                    value={maxStreams}
                    onChange={(e) => setMaxStreams(e.target.value)}
                    placeholder={`Group default (${selectedGroup.max_streams > 0 ? selectedGroup.max_streams : "Unlimited"})`}
                  />
                </div>
              </div>

              <div className="border-border bg-card/40 flex items-start gap-2.5 rounded-lg border px-3.5 py-2.5">
                <Switch
                  id="gp-transcode"
                  checked={canTranscode ? transcodeAllowed : false}
                  disabled={!canTranscode}
                  onCheckedChange={setTranscodeAllowed}
                  className="mt-0.5 shrink-0"
                />
                <div>
                  <Label htmlFor="gp-transcode" className="cursor-pointer text-xs font-medium">
                    Allow Transcoding
                  </Label>
                  <p className="text-muted-foreground text-[0.7rem]">
                    {canTranscode
                      ? "Disable to keep this guest on Direct Play / Remux only."
                      : "Transcoding is disabled on the selected group."}
                  </p>
                </div>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="gp-note">Manager Note (optional)</Label>
                <Input
                  id="gp-note"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  placeholder="e.g. Lounge Roku TV"
                  maxLength={200}
                />
              </div>

              <DialogFooter>
                <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                  Cancel
                </Button>
                <Button type="submit" disabled={creating}>
                  <Sparkles className="h-4 w-4" />
                  {creating ? "Minting Pass..." : "Create Guest Pass"}
                </Button>
              </DialogFooter>
            </form>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle className="flex items-center gap-2">
                <ShieldCheck className="text-success-label h-5 w-5" />
                Guest Pass Ready — {result.label}
              </DialogTitle>
              <DialogDescription>
                Have your guest scan the QR code to open Silo, then enter the credentials below.
                Save or print this password now — it will not be shown again.
              </DialogDescription>
            </DialogHeader>

            <div className="space-y-4">
              {/* QR + Key Badges */}
              <div className="border-border bg-surface/60 flex flex-col items-center gap-4 rounded-xl border p-4 sm:flex-row sm:items-start">
                <div className="shrink-0 rounded-xl bg-white p-2.5 shadow-sm">
                  {qrDataUrl ? (
                    <img
                      src={qrDataUrl}
                      alt="Silo guest login QR code"
                      className="h-[168px] w-[168px] block"
                    />
                  ) : (
                    <div className="flex h-[168px] w-[168px] items-center justify-center text-xs text-zinc-500">
                      Generating QR...
                    </div>
                  )}
                </div>

                <div className="min-w-0 flex-1 space-y-2.5 text-xs">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge variant="secondary">
                      {result.sub_group_name || selectedGroup.name}
                    </Badge>
                    <Badge
                      variant={result.expiry_action === "delete" ? "warning" : "info"}
                    >
                      {result.expiry_action === "delete" ? (
                        <>
                          <Trash2 className="h-3 w-3" />
                          Auto-Deletes
                        </>
                      ) : (
                        <>
                          <UserX className="h-3 w-3" />
                          Auto-Disables
                        </>
                      )}
                    </Badge>
                  </div>

                  <div className="space-y-1">
                    <div className="text-muted-foreground text-[0.6875rem] font-medium uppercase">
                      Server URL
                    </div>
                    <div className="flex items-center gap-1.5">
                      <code className="border-border bg-background/80 flex-1 truncate rounded border px-2 py-1 font-mono text-[0.72rem]">
                        {loginUrl}
                      </code>
                      <Button
                        size="icon-xs"
                        variant="outline"
                        aria-label="Copy server URL"
                        onClick={() => void copyText(loginUrl, "url", "server URL")}
                      >
                        {copiedField === "url" ? (
                          <Check className="h-3 w-3" />
                        ) : (
                          <Copy className="h-3 w-3" />
                        )}
                      </Button>
                    </div>
                  </div>

                  <div className="space-y-1">
                    <div className="text-muted-foreground text-[0.6875rem] font-medium uppercase">
                      Username
                    </div>
                    <div className="flex items-center gap-1.5">
                      <code className="border-border bg-background/80 flex-1 truncate rounded border px-2 py-1 font-mono text-xs font-semibold">
                        {result.username}
                      </code>
                      <Button
                        size="icon-xs"
                        variant="outline"
                        aria-label="Copy username"
                        onClick={() => void copyText(result.username, "user", "username")}
                      >
                        {copiedField === "user" ? (
                          <Check className="h-3 w-3" />
                        ) : (
                          <Copy className="h-3 w-3" />
                        )}
                      </Button>
                    </div>
                  </div>

                  <div className="space-y-1">
                    <div className="text-muted-foreground text-[0.6875rem] font-medium uppercase">
                      Password
                    </div>
                    <div className="flex items-center gap-1.5">
                      <code className="border-primary/40 bg-primary/8 text-foreground flex-1 truncate rounded border px-2 py-1 font-mono text-xs font-bold">
                        {result.password}
                      </code>
                      <Button
                        size="icon-xs"
                        variant="outline"
                        aria-label="Copy password"
                        onClick={() => void copyText(result.password, "pass", "password")}
                      >
                        {copiedField === "pass" ? (
                          <Check className="h-3 w-3" />
                        ) : (
                          <Copy className="h-3 w-3" />
                        )}
                      </Button>
                    </div>
                  </div>
                </div>
              </div>

              <div className="border-border bg-card/50 text-muted-foreground flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3.5 py-2.5 text-xs">
                <span className="flex items-center gap-1.5">
                  <Clock className="h-3.5 w-3.5 shrink-0" />
                  Expires <strong className="text-foreground">{formatDateTime(result.expires_at)}</strong>
                </span>
                <span className="tabular-nums">{formatExpiryRelative(result.expires_at)}</span>
              </div>
            </div>

            <DialogFooter className="flex-wrap items-center justify-between gap-2 pt-2 sm:flex-row sm:justify-between">
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    void copyText(buildPassDetailsText(result), "all", "guest pass details")
                  }
                >
                  {copiedField === "all" ? (
                    <Check className="h-3.5 w-3.5" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  {copiedField === "all" ? "Copied Details" : "Copy Pass Details"}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  onClick={() => handlePrintPass(result)}
                >
                  <Printer className="h-3.5 w-3.5" />
                  Print Pass
                </Button>
              </div>
              <Button type="button" size="sm" onClick={() => onOpenChange(false)}>
                Done
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
