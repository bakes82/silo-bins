import {
  AlertTriangle,
  CheckCircle2,
  ClipboardCopy,
  HelpCircle,
  Info,
  Loader2,
  Send,
  ShieldCheck,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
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
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { formatDateTime } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import type { PlaybackHelpDiagnosis } from "@/types";

interface PlaybackHelpDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onAskExtraTime?: () => void;
  onOpenDevicesTab?: () => void;
}

function makeIdempotencyKey(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `help_${crypto.randomUUID()}`;
  }
  return `help_${Date.now()}_${Math.random().toString(36).slice(2, 10)}`;
}

export function PlaybackHelpDialog({
  open,
  onOpenChange,
  onAskExtraTime,
  onOpenDevicesTab,
}: PlaybackHelpDialogProps) {
  const { terms } = useTerms();
  const [loading, setLoading] = useState(false);
  const [diagnoseError, setDiagnoseError] = useState<string | null>(null);
  const [diagnosis, setDiagnosis] = useState<PlaybackHelpDiagnosis | null>(null);

  const [includeDevice, setIncludeDevice] = useState(true);
  const [includeTitle, setIncludeTitle] = useState(true);
  const [description, setDescription] = useState("");
  const [idempotencyKey, setIdempotencyKey] = useState(makeIdempotencyKey);
  const [submitting, setSubmitting] = useState(false);
  const [submittedId, setSubmittedId] = useState<string | null>(null);

  const runDiagnosis = useCallback(async () => {
    setLoading(true);
    setDiagnoseError(null);
    try {
      const res = await api.diagnoseMyBinPlaybackHelp({});
      setDiagnosis(res);
    } catch (err) {
      setDiagnoseError(
        getErrorMessage(err, "Couldn't reach the server right now. You can copy a local summary below."),
      );
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) return;
    setDiagnosis(null);
    setDiagnoseError(null);
    setIncludeDevice(true);
    setIncludeTitle(true);
    setDescription("");
    setSubmittedId(null);
    setIdempotencyKey(makeIdempotencyKey());
    void runDiagnosis();
  }, [open, runDiagnosis]);

  const summaryPlainText = useMemo(() => {
    const d = diagnosis?.diagnostic;
    const lines = [
      "Silo Playback Help Summary (Redacted)",
      `Correlation ID: ${d?.correlation_id ?? "offline-local"}`,
      `Plugin Version: ${d?.plugin_version ?? "unknown"}`,
      `Evaluated At: ${d?.evaluated_at ?? new Date().toISOString()}`,
      `Policy Status: ${d?.policy_status ?? "unavailable"} (${d?.policy_reason_code ?? "offline"})`,
      `Freshness: ${d?.freshness ?? "offline"}`,
      `Service Health: ${d?.service_health_status ?? "unreachable"}`,
    ];
    if (d?.active_maintenance_title) {
      lines.push(`Active Maintenance: ${d.active_maintenance_title}`);
    }
    if (includeDevice && d?.optional_device_label) {
      lines.push(`Device: ${d.optional_device_label}`);
    }
    if (includeTitle && d?.optional_title_label) {
      lines.push(`Title: ${d.optional_title_label}`);
    }
    if (description.trim()) {
      lines.push(`Note: ${description.trim()}`);
    }
    return lines.join("\n");
  }, [diagnosis, includeDevice, includeTitle, description]);

  async function handleCopySummary() {
    try {
      await navigator.clipboard.writeText(summaryPlainText);
      toast.success("Copied redacted diagnostic summary to clipboard.");
    } catch {
      toast.error("Could not access clipboard.");
    }
  }

  async function handleSubmitReport(e: React.FormEvent) {
    e.preventDefault();
    if (submitting) return;
    setSubmitting(true);
    try {
      const res = await api.submitMyBinSupportReport({
        correlation_id: diagnosis?.diagnostic.correlation_id,
        description: description.trim() || undefined,
        include_device_label: includeDevice,
        include_title_label: includeTitle,
        device_label: diagnosis?.diagnostic.optional_device_label,
        title_label: diagnosis?.diagnostic.optional_title_label,
        idempotency_key: idempotencyKey,
      });
      setSubmittedId(res.report.id);
      toast.success(
        res.deduplicated
          ? "This help report was already delivered."
          : `Sent redacted diagnostic summary to your ${terms.manager_role} and server owner.`,
      );
    } catch (err) {
      toast.error(
        getErrorMessage(
          err,
          "Could not deliver report right now. Use Copy Summary to share it manually.",
        ),
      );
    } finally {
      setSubmitting(false);
    }
  }

  const hasKnownCause = Boolean(diagnosis && diagnosis.known_cause && diagnosis.known_cause !== "none");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <HelpCircle className="text-primary h-5 w-5" />
            Playback Help
          </DialogTitle>
          <DialogDescription>
            Check if a {terms.group_singular} schedule ({terms.schedules}), limit, or maintenance
            window explains what happened — or send a privacy-safe diagnostic summary.
          </DialogDescription>
        </DialogHeader>

        {loading ? (
          <div className="text-muted-foreground flex items-center justify-center gap-2 py-8 text-sm">
            <Loader2 className="h-4 w-4 animate-spin" />
            Checking your {terms.group_singular} viewing status...
          </div>
        ) : (
          <form onSubmit={(e) => void handleSubmitReport(e)} className="flex flex-col gap-4">
            {/* Step 1: Immediate Known-Cause Check */}
            {diagnoseError ? (
              <div className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2.5 rounded-xl border p-3.5 text-xs">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                <div className="space-y-1">
                  <div className="font-semibold">Server unreachable</div>
                  <p>{diagnoseError}</p>
                </div>
              </div>
            ) : diagnosis ? (
              <div
                className={
                  hasKnownCause
                    ? "border-warning/35 bg-warning/10 rounded-xl border p-3.5 space-y-2"
                    : "border-emerald-500/30 bg-emerald-500/8 rounded-xl border p-3.5 space-y-1.5"
                }
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-sm font-semibold">
                    {hasKnownCause ? (
                      <Info className="text-warning-label h-4 w-4 shrink-0" />
                    ) : (
                      <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-500" />
                    )}
                    <span>{diagnosis.known_cause_headline}</span>
                  </div>
                  <Badge variant={hasKnownCause ? "warning" : "success"} className="text-[0.65rem]">
                    {diagnosis.known_cause === "none" ? "Rules clear" : diagnosis.known_cause}
                  </Badge>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  {diagnosis.known_cause_detail}
                </p>
                {hasKnownCause && (
                  <div className="flex flex-wrap items-center gap-2 pt-1">
                    {diagnosis.next_action === "ask_extra_time" && onAskExtraTime && (
                      <Button
                        type="button"
                        size="sm"
                        onClick={() => {
                          onOpenChange(false);
                          onAskExtraTime();
                        }}
                      >
                        {diagnosis.next_action_label || "Ask for extra time"}
                      </Button>
                    )}
                    {diagnosis.next_action === "view_my_devices" && onOpenDevicesTab && (
                      <Button
                        type="button"
                        size="sm"
                        onClick={() => {
                          onOpenChange(false);
                          onOpenDevicesTab();
                        }}
                      >
                        {diagnosis.next_action_label || "View my devices"}
                      </Button>
                    )}
                  </div>
                )}
              </div>
            ) : null}

            {/* Step 2: Reviewable Redacted Diagnostic Preview */}
            <div className="border-border bg-surface/50 space-y-2.5 rounded-xl border p-3.5">
              <div className="flex items-center justify-between gap-2">
                <span className="flex items-center gap-1.5 text-xs font-semibold">
                  <ShieldCheck className="text-primary h-3.5 w-3.5" />
                  What will be shared (redacted preview)
                </span>
                <span className="text-muted-foreground text-[0.68rem]">
                  Zero passwords, tokens, IPs, or other people&apos;s info
                </span>
              </div>

              <dl className="grid grid-cols-2 gap-x-3 gap-y-1.5 text-xs">
                <div>
                  <dt className="text-muted-foreground text-[0.68rem]">Correlation ID</dt>
                  <dd className="font-mono font-medium">
                    {diagnosis?.diagnostic.correlation_id ?? "offline-local"}
                  </dd>
                </div>
                <div>
                  <dt className="text-muted-foreground text-[0.68rem]">Policy Reason</dt>
                  <dd className="font-medium">
                    {diagnosis?.diagnostic.policy_reason_code ?? "offline"}
                  </dd>
                </div>
                <div>
                  <dt className="text-muted-foreground text-[0.68rem]">Service Health</dt>
                  <dd className="font-medium capitalize">
                    {diagnosis?.diagnostic.service_health_status ?? "unreachable"}
                  </dd>
                </div>
                <div>
                  <dt className="text-muted-foreground text-[0.68rem]">Checked At</dt>
                  <dd className="tabular-nums">
                    {diagnosis?.diagnostic.evaluated_at
                      ? formatDateTime(diagnosis.diagnostic.evaluated_at)
                      : "Just now"}
                  </dd>
                </div>
                {includeDevice && diagnosis?.diagnostic.optional_device_label && (
                  <div className="col-span-2">
                    <dt className="text-muted-foreground text-[0.68rem]">Device</dt>
                    <dd className="font-medium">{diagnosis.diagnostic.optional_device_label}</dd>
                  </div>
                )}
                {includeTitle && diagnosis?.diagnostic.optional_title_label && (
                  <div className="col-span-2">
                    <dt className="text-muted-foreground text-[0.68rem]">Title</dt>
                    <dd className="font-medium">{diagnosis.diagnostic.optional_title_label}</dd>
                  </div>
                )}
              </dl>

              {/* Left-aligned privacy toggles */}
              <div className="border-border/60 flex flex-col gap-2 border-t pt-2.5">
                <div className="flex items-center gap-2.5">
                  <Switch
                    id="help-include-device"
                    checked={includeDevice}
                    onCheckedChange={setIncludeDevice}
                    disabled={Boolean(submittedId)}
                  />
                  <Label htmlFor="help-include-device" className="cursor-pointer text-xs">
                    Include device name
                    {diagnosis?.diagnostic.optional_device_label
                      ? ` (${diagnosis.diagnostic.optional_device_label})`
                      : " (if detected)"}
                  </Label>
                </div>
                <div className="flex items-center gap-2.5">
                  <Switch
                    id="help-include-title"
                    checked={includeTitle}
                    onCheckedChange={setIncludeTitle}
                    disabled={Boolean(submittedId)}
                  />
                  <Label htmlFor="help-include-title" className="cursor-pointer text-xs">
                    Include title name
                    {diagnosis?.diagnostic.optional_title_label
                      ? ` (${diagnosis.diagnostic.optional_title_label})`
                      : " (if detected)"}
                  </Label>
                </div>
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <div className="flex items-center justify-between">
                <Label htmlFor="help-desc">What happened? (optional)</Label>
                <span className="text-muted-foreground text-[0.68rem] tabular-nums">
                  {description.length}/500
                </span>
              </div>
              <Textarea
                id="help-desc"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
                placeholder="e.g. Video froze on the TV app after pressing play."
                maxLength={500}
                rows={2}
                disabled={Boolean(submittedId)}
              />
            </div>

            {submittedId && (
              <div className="border-emerald-500/35 bg-emerald-500/10 flex items-center gap-2 rounded-xl border px-3 py-2 text-xs text-emerald-600 dark:text-emerald-400">
                <CheckCircle2 className="h-4 w-4 shrink-0" />
                <span>
                  Report delivered (reference <code className="font-mono">{submittedId}</code>).
                  Submitting a report does not change any viewing limits.
                </span>
              </div>
            )}

            <DialogFooter className="flex-wrap gap-2">
              <Button
                type="button"
                variant="outline"
                onClick={() => void handleCopySummary()}
              >
                <ClipboardCopy className="h-4 w-4" />
                Copy Summary
              </Button>
              <Button
                type="button"
                variant="outline"
                onClick={() => onOpenChange(false)}
                disabled={submitting}
              >
                Close
              </Button>
              {!submittedId && !diagnoseError && (
                <Button type="submit" disabled={submitting}>
                  {submitting ? (
                    <Loader2 className="h-4 w-4 animate-spin" />
                  ) : (
                    <Send className="h-4 w-4" />
                  )}
                  {submitting ? "Sending..." : "Submit Report"}
                </Button>
              )}
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
