import { useEffect, useState } from "react";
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
import { Textarea } from "@/components/ui/textarea";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import type { BudgetMode, BinTemplate, BinTemplateInput } from "@/types";

interface BinTemplateDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editingTemplate: BinTemplate | null;
  onSaved: (template: BinTemplate, openCreateBin: boolean) => Promise<void> | void;
}

export function BinTemplateDialog({
  open,
  onOpenChange,
  editingTemplate,
  onSaved,
}: BinTemplateDialogProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [maxAccounts, setMaxAccounts] = useState("8");
  const [budgetMode, setBudgetMode] = useState<BudgetMode>("oversubscribed");
  const [recommendedStreams, setRecommendedStreams] = useState("");
  const [recommendedTranscodes, setRecommendedTranscodes] = useState("");

  const [allowSubBins, setAllowSubBins] = useState(true);
  const [allowSharedCollections, setAllowSharedCollections] = useState(true);
  const [allowHomeLayout, setAllowHomeLayout] = useState(true);
  const [autoApplyHomeLayout, setAutoApplyHomeLayout] = useState(false);
  const [allowStopStreams, setAllowStopStreams] = useState(true);
  const [allowRequestModeration, setAllowRequestModeration] = useState(true);
  const [allowInsights, setAllowInsights] = useState(true);
  const [dormantAutoDisableDays, setDormantAutoDisableDays] = useState(0);

  const [preloadCreateBin, setPreloadCreateBin] = useState(true);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open) return;
    if (editingTemplate) {
      setName(editingTemplate.name);
      setDescription(editingTemplate.description || "");
      setMaxAccounts(String(editingTemplate.max_accounts || 8));
      setBudgetMode(
        editingTemplate.budget_mode === "strict_seats" ? "strict_seats" : "oversubscribed",
      );
      setRecommendedStreams(
        editingTemplate.recommended_group_max_streams
          ? String(editingTemplate.recommended_group_max_streams)
          : "",
      );
      setRecommendedTranscodes(
        editingTemplate.recommended_group_max_transcodes
          ? String(editingTemplate.recommended_group_max_transcodes)
          : "",
      );
      setAllowSubBins(editingTemplate.allow_sub_bins);
      setAllowSharedCollections(editingTemplate.allow_shared_collections);
      setAllowHomeLayout(editingTemplate.allow_home_layout);
      setAutoApplyHomeLayout(editingTemplate.auto_apply_home_layout);
      setAllowStopStreams(editingTemplate.allow_stop_streams);
      setAllowRequestModeration(editingTemplate.allow_request_moderation);
      setAllowInsights(editingTemplate.allow_insights !== false);
      setDormantAutoDisableDays(editingTemplate.dormant_auto_disable_days ?? 0);
      setPreloadCreateBin(false);
    } else {
      setName("");
      setDescription("");
      setMaxAccounts("8");
      setBudgetMode("oversubscribed");
      setRecommendedStreams("");
      setRecommendedTranscodes("");
      setAllowSubBins(true);
      setAllowSharedCollections(true);
      setAllowHomeLayout(true);
      setAutoApplyHomeLayout(false);
      setAllowStopStreams(true);
      setAllowRequestModeration(true);
      setAllowInsights(true);
      setDormantAutoDisableDays(0);
      setPreloadCreateBin(true);
    }
  }, [open, editingTemplate]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const trimmedName = name.trim();
    if (!trimmedName) {
      toast.error("Template name is required.");
      return;
    }

    const payload: BinTemplateInput = {
      name: trimmedName,
      description: description.trim(),
      max_accounts: Math.max(1, Number.parseInt(maxAccounts, 10) || 8),
      budget_mode: budgetMode,
      allow_sub_bins: allowSubBins,
      allow_shared_collections: allowSharedCollections,
      allow_home_layout: allowHomeLayout,
      allow_stop_streams: allowStopStreams,
      allow_request_moderation: allowRequestModeration,
      allow_insights: allowInsights,
      dormant_auto_disable_days: dormantAutoDisableDays,
      auto_apply_home_layout: allowHomeLayout && autoApplyHomeLayout,
      recommended_group_max_streams: Math.max(0, Number.parseInt(recommendedStreams, 10) || 0),
      recommended_group_max_transcodes: Math.max(
        0,
        Number.parseInt(recommendedTranscodes, 10) || 0,
      ),
    };

    setSaving(true);
    try {
      let saved: BinTemplate;
      if (editingTemplate) {
        saved = await api.updateBinTemplate(editingTemplate.id, payload);
        toast.success(`Updated template "${trimmedName}".`);
      } else {
        saved = await api.createBinTemplate(payload);
        toast.success(
          preloadCreateBin
            ? `Created template "${trimmedName}" — pre-loaded into Create Bin.`
            : `Created template "${trimmedName}".`,
        );
      }
      onOpenChange(false);
      await onSaved(saved, !editingTemplate && preloadCreateBin);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save Bin template."));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {editingTemplate
              ? `Edit Template — ${editingTemplate.name}`
              : `Create ${terms.group_singular} Template`}
          </DialogTitle>
          <DialogDescription>
            Save reusable {terms.group_singular} settings (account limits, budget mode, and delegated capabilities) so
            you can spin up consistent {terms.group_plural} via the UI or API.
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="space-y-5">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-2">
              <Label htmlFor="tpl-name">Template Name</Label>
              <Input
                id="tpl-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="e.g. Plan A (10s / 5t)"
                required
              />
            </div>

            <div className="space-y-2">
              <Label htmlFor="tpl-max-accounts">Max Accounts</Label>
              <Input
                id="tpl-max-accounts"
                type="number"
                min={1}
                max={200}
                value={maxAccounts}
                onChange={(e) => setMaxAccounts(e.target.value)}
              />
            </div>
          </div>

          <div className="space-y-2">
            <Label htmlFor="tpl-desc">Default Description</Label>
            <Textarea
              id="tpl-desc"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder="Optional description pre-filled onto Bins created from this template."
              rows={2}
            />
          </div>

          <div className="grid gap-4 sm:grid-cols-3">
            <div className="flex flex-col gap-1.5 sm:col-span-1">
              <Label htmlFor="tpl-budget-mode">Stream Budget Mode</Label>
              <Select
                value={budgetMode}
                onValueChange={(v) => setBudgetMode(v as BudgetMode)}
              >
                <SelectTrigger id="tpl-budget-mode">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="oversubscribed">Oversubscribed Pool</SelectItem>
                  <SelectItem value="strict_seats">Strict Seats</SelectItem>
                </SelectContent>
              </Select>
            </div>

            <div className="space-y-2">
              <Label htmlFor="tpl-rec-streams">Target Group Streams</Label>
              <Input
                id="tpl-rec-streams"
                type="number"
                min={0}
                max={1000}
                value={recommendedStreams}
                onChange={(e) => setRecommendedStreams(e.target.value)}
                placeholder="Optional (e.g. 10)"
              />
            </div>

            <div className="space-y-2">
              <Label htmlFor="tpl-rec-transcodes">Target Group Transcodes</Label>
              <Input
                id="tpl-rec-transcodes"
                type="number"
                min={0}
                max={1000}
                value={recommendedTranscodes}
                onChange={(e) => setRecommendedTranscodes(e.target.value)}
                placeholder="Optional (e.g. 5)"
              />
            </div>
          </div>
          <p className="text-muted-foreground -mt-3 text-xs">
            Target group streams/transcodes are advisory hints shown when pairing a template with an
            Access Group—actual ceilings are always enforced by Silo core.
          </p>

          <div className="space-y-2.5">
            <Label>Delegated Capabilities</Label>
            <div className="border-border bg-card/40 grid gap-3 rounded-lg border p-3.5 sm:grid-cols-2">
              <TemplateToggle
                id="tpl-cap-subbins"
                title={`Nested ${terms.subgroup_plural}`}
                desc={`Create nested Access Groups clamped under this ${terms.group_singular}'s ceiling.`}
                checked={hasCap("subgroups") && allowSubBins}
                disabled={!hasCap("subgroups")}
                missingScope={!hasCap("subgroups") ? "admin:access-groups:subgroups" : undefined}
                onCheckedChange={setAllowSubBins}
              />
              <TemplateToggle
                id="tpl-cap-collections"
                title={terms.collection_plural}
                desc={`Curate and mirror ${terms.collection_plural.toLowerCase()} across ${terms.group_singular} member accounts.`}
                checked={hasCap("collections") && allowSharedCollections}
                disabled={!hasCap("collections")}
                missingScope={!hasCap("collections") ? "admin:users:collections" : undefined}
                onCheckedChange={setAllowSharedCollections}
              />
              <TemplateToggle
                id="tpl-cap-home"
                title="Default Home Screen"
                desc="Design and push recommended Home rows to members."
                checked={hasCap("home_sections") && allowHomeLayout}
                disabled={!hasCap("home_sections")}
                missingScope={!hasCap("home_sections") ? "admin:users:sections" : undefined}
                onCheckedChange={setAllowHomeLayout}
              />
              <TemplateToggle
                id="tpl-cap-auto-home"
                title="Auto-apply Home Layout"
                desc={`Automatically apply the ${terms.group_singular} Home layout to new members.`}
                checked={hasCap("home_sections") && allowHomeLayout && autoApplyHomeLayout}
                disabled={!hasCap("home_sections") || !allowHomeLayout}
                missingScope={!hasCap("home_sections") ? "admin:users:sections" : undefined}
                onCheckedChange={setAutoApplyHomeLayout}
              />
              <TemplateToggle
                id="tpl-cap-streams"
                title="Live Stream Controls"
                desc={`Allow ${terms.manager_role}s to message or stop active ${terms.group_singular} streams.`}
                checked={hasCap("sessions_control") && allowStopStreams}
                disabled={!hasCap("sessions_control")}
                missingScope={!hasCap("sessions_control") ? "admin:sessions:control" : undefined}
                onCheckedChange={setAllowStopStreams}
              />
              <TemplateToggle
                id="tpl-cap-requests"
                title="Request Moderation"
                desc={`Approve or decline media requests filed by ${terms.group_singular} members.`}
                checked={hasCap("requests_moderate") && allowRequestModeration}
                disabled={!hasCap("requests_moderate")}
                missingScope={!hasCap("requests_moderate") ? "admin:requests:moderate" : undefined}
                onCheckedChange={setAllowRequestModeration}
              />
              <TemplateToggle
                id="tpl-cap-insights"
                title={`Activity & ${terms.insights}`}
                desc={`View ${terms.group_singular} watch-time analytics, hourly activity, and transcode ratios.`}
                checked={hasCap("monitor_read") && allowInsights}
                disabled={!hasCap("monitor_read")}
                missingScope={!hasCap("monitor_read") ? "admin:monitor:read" : undefined}
                onCheckedChange={setAllowInsights}
              />
            </div>
          </div>

          {!editingTemplate && (
            <label className="border-border bg-card/40 flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 text-xs">
              <Checkbox
                checked={preloadCreateBin}
                onCheckedChange={(v) => setPreloadCreateBin(Boolean(v))}
                className="mt-0.5"
              />
              <div>
                <div className="text-foreground font-medium">
                  Pre-load Create Bin screen after saving
                </div>
                <div className="text-muted-foreground mt-0.5">
                  Immediately opens the Create Bin dialog pre-filled with this template so you can
                  bind it to a top-level Access Group right away.
                </div>
              </div>
            </label>
          )}

          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={saving}>
              {saving
                ? "Saving..."
                : editingTemplate
                  ? "Save Template"
                  : preloadCreateBin
                    ? "Create Template & Pre-load Bin"
                    : "Create Template"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function TemplateToggle({
  id,
  title,
  desc,
  checked,
  disabled,
  missingScope,
  onCheckedChange,
}: {
  id: string;
  title: string;
  desc: string;
  checked: boolean;
  disabled?: boolean;
  missingScope?: string;
  onCheckedChange: (checked: boolean) => void;
}) {
  return (
    <div className={`flex items-start gap-2.5 ${disabled ? "opacity-65" : ""}`}>
      <Switch
        id={id}
        checked={checked}
        disabled={disabled}
        onCheckedChange={onCheckedChange}
        className="mt-0.5 shrink-0"
      />
      <div className="space-y-0.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <Label
            htmlFor={id}
            className={`text-xs font-medium ${disabled ? "cursor-not-allowed" : "cursor-pointer"}`}
          >
            {title}
          </Label>
          {missingScope && (
            <Badge variant="warning" className="px-1.5 py-0 font-mono text-[0.6rem]">
              Requires {missingScope} scope
            </Badge>
          )}
        </div>
        <p className="text-muted-foreground text-[0.7rem] leading-snug">{desc}</p>
      </div>
    </div>
  );
}
