import {
  AlertTriangle,
  CheckCircle2,
  FolderHeart,
  Info,
  LayoutTemplate,
  Loader2,
  RefreshCw,
  RotateCcw,
  Sparkles,
  Users,
  XCircle,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage, isAbortError } from "@/api";
import { ErrorBanner } from "@/components/StateScreens";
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
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { WizardStepper, type WizardStepDef } from "@/components/ui/wizard";
import { formatProfileOptionLabel } from "@/lib/profiles";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  BinMemberProfileOption,
  BinOverview,
  FamilyShelfPreview,
  FamilyShelfShareResult,
  FamilyShelfTargetScopeKind,
  SourceCollectionItem,
} from "@/types";

interface ShareShelfDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  overview: BinOverview;
  isAdmin: boolean;
  initialCollections?: SourceCollectionItem[];
  onCompleted: () => Promise<void> | void;
}

export function ShareShelfDialog({
  open,
  onOpenChange,
  overview,
  isAdmin,
  initialCollections,
  onCompleted,
}: ShareShelfDialogProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canHomeSections = hasCap("home_sections");
  const canCatalogRead = hasCap("catalog_read");
  const { bin } = overview;
  const subGroups = overview.sub_groups ?? [];
  const allowHomeLayout = canHomeSections && (isAdmin || bin.allow_home_layout);

  const shelfSteps = useMemo<ReadonlyArray<WizardStepDef>>(
    () => [
      {
        id: "pick",
        title: `Pick ${terms.collection_singular} & Audience`,
        subtitle: `Choose an existing ${terms.collection_singular.toLowerCase()} and who in this ${terms.group_singular} should see it.`,
      },
      {
        id: "preview",
        title: "Preview & Pin to Home",
        subtitle: "Verify which titles each profile will see and whether to pin on Home.",
      },
      {
        id: "status",
        title: "Share Status",
        subtitle: "Per-person mirror sync and Home screen results.",
      },
    ],
    [terms.collection_singular, terms.group_singular],
  );

  const [step, setStep] = useState(0);
  const [maxStep, setMaxStep] = useState(0);

  const [collections, setCollections] = useState<SourceCollectionItem[]>([]);
  const [profiles, setProfiles] = useState<BinMemberProfileOption[]>([]);
  const [loadingInit, setLoadingInit] = useState(false);

  const [selectedSourceId, setSelectedSourceId] = useState("");
  const [scopeKind, setScopeKind] = useState<FamilyShelfTargetScopeKind>("bin");
  const [targetGroupId, setTargetGroupId] = useState<string>("");
  const [selectedProfileKeys, setSelectedProfileKeys] = useState<string[]>([]);
  const [pinToHome, setPinToHome] = useState(true);

  const [preview, setPreview] = useState<FamilyShelfPreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState<string | null>(null);

  const [sharing, setSharing] = useState(false);
  const [shareResult, setShareResult] = useState<FamilyShelfShareResult | null>(null);
  const [retryingSync, setRetryingSync] = useState(false);

  const prevOpenRef = useRef(false);
  const previewAbortRef = useRef<AbortController | null>(null);

  const selectedSource = useMemo(
    () => collections.find((c) => c.source_collection_id === selectedSourceId) ?? null,
    [collections, selectedSourceId],
  );

  // Reset state on open transition
  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    prevOpenRef.current = open;
    if (!open || wasOpen) return;

    setStep(0);
    setMaxStep(0);
    setScopeKind("bin");
    setTargetGroupId(subGroups[0]?.id ?? "");
    setSelectedProfileKeys([]);
    setPinToHome(allowHomeLayout);
    setPreview(null);
    setPreviewError(null);
    setShareResult(null);

    let cancelled = false;
    setLoadingInit(true);
    const loadCols =
      initialCollections && initialCollections.length > 0
        ? Promise.resolve(initialCollections)
        : api.listSourceCollections(bin.id);
    Promise.all([loadCols, api.listBinMemberProfiles(bin.id)])
      .then(([cols, profs]) => {
        if (cancelled) return;
        setCollections(cols);
        setProfiles(profs);
        setSelectedSourceId(cols[0]?.source_collection_id ?? "");
      })
      .catch((err) => {
        if (!cancelled) {
          toast.error(
            getErrorMessage(
              err,
              `Could not load ${terms.collection_plural.toLowerCase()} and profiles.`,
            ),
          );
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingInit(false);
      });

    return () => {
      cancelled = true;
    };
  }, [open, bin.id, initialCollections, subGroups, allowHomeLayout, terms.collection_plural]);

  const buildInput = useCallback(() => {
    return {
      source_collection_id: selectedSourceId,
      source_user_id: selectedSource?.source_user_id,
      source_profile_id: selectedSource?.source_profile_id,
      target_scope_kind: scopeKind,
      target_group_id: scopeKind === "sub_group" ? Number(targetGroupId) || undefined : undefined,
      target_profile_mode:
        scopeKind === "profile" ? ("specific" as const) : ("all" as const),
      target_profile_keys: scopeKind === "profile" ? selectedProfileKeys : undefined,
      pin_to_home: allowHomeLayout && pinToHome,
    };
  }, [
    selectedSourceId,
    selectedSource,
    scopeKind,
    targetGroupId,
    selectedProfileKeys,
    allowHomeLayout,
    pinToHome,
  ]);

  const loadPreview = useCallback(async () => {
    if (!selectedSourceId) return;
    previewAbortRef.current?.abort();
    const controller = new AbortController();
    previewAbortRef.current = controller;
    setPreviewLoading(true);
    setPreviewError(null);
    try {
      const res = await api.previewFamilyShelf(bin.id, buildInput(), {
        signal: controller.signal,
      });
      if (!controller.signal.aborted) {
        setPreview(res);
      }
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) return;
      setPreviewError(getErrorMessage(err, "Failed to generate shelf preview."));
    } finally {
      if (!controller.signal.aborted) setPreviewLoading(false);
    }
  }, [bin.id, selectedSourceId, buildInput]);

  useEffect(() => {
    if (open && step === 1) {
      void loadPreview();
    }
    return () => {
      previewAbortRef.current?.abort();
    };
  }, [open, step, loadPreview]);

  function toggleProfileKey(key: string) {
    setSelectedProfileKeys((prev) =>
      prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key],
    );
  }

  const step1Valid =
    Boolean(selectedSourceId) &&
    (scopeKind === "bin" ||
      (scopeKind === "sub_group" && Boolean(targetGroupId)) ||
      (scopeKind === "profile" && selectedProfileKeys.length > 0));

  async function handleShareNow() {
    setSharing(true);
    try {
      const res = await api.shareFamilyShelf(bin.id, {
        ...buildInput(),
        expected_preview_version: preview?.preview_version,
      });
      setShareResult(res);
      setStep(2);
      setMaxStep(2);
      if (res.partial_failure) {
        toast.warning(
          `Shared "${res.collection_title}" with partial failures (${res.failed_count} mirror error(s)).`,
        );
      } else {
        toast.success(
          res.pin_to_home
            ? `Shared "${res.collection_title}" and pinned to Home for ${res.synced_count} profile(s).`
            : `Shared "${res.collection_title}" to ${res.synced_count} profile(s).`,
        );
      }
      await onCompleted();
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to share ${terms.collection_singular.toLowerCase()}.`));
      void loadPreview();
    } finally {
      setSharing(false);
    }
  }

  async function handleRetrySync() {
    if (!shareResult?.retry_collection_id) return;
    setRetryingSync(true);
    try {
      const synced = await api.syncCollection(bin.id, shareResult.retry_collection_id);
      const mirrors = Object.values(synced.mirrors ?? {});
      const failed = mirrors.filter((m) => Boolean(m.last_error)).length;
      if (failed > 0) {
        toast.warning(`Retry finished with ${failed} mirror error(s) remaining.`);
      } else {
        toast.success(`All mirrors for "${synced.title}" are now synced.`);
      }
      // Refresh outcome list from latest mirror telemetry
      setShareResult((prev) => {
        if (!prev) return prev;
        const nextRecipients = (prev.recipients ?? []).map((r) => {
          const key = `${r.user_id}:${r.profile_id}`;
          const ms = synced.mirrors?.[key];
          if (!ms) return r;
          return {
            ...r,
            synced_items: ms.synced_items,
            skipped_items: Math.max(ms.filtered_items, (ms.skipped_items ?? []).length),
            mirror_ok: !ms.last_error,
            mirror_error: ms.last_error || undefined,
          };
        });
        const nextSynced = nextRecipients.filter((r) => r.mirror_ok).length;
        const nextFailed = nextRecipients.filter((r) => !r.mirror_ok).length;
        return {
          ...prev,
          synced_count: nextSynced,
          failed_count: nextFailed,
          partial_failure: nextFailed > 0 || prev.home_failed_count > 0,
          recipients: nextRecipients,
        };
      });
      await onCompleted();
    } catch (err) {
      toast.error(
        getErrorMessage(err, `Failed to retry ${terms.collection_singular.toLowerCase()} sync.`),
      );
    } finally {
      setRetryingSync(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(o) => !sharing && onOpenChange(o)}>
      <DialogContent className="flex max-h-[90vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <div className="border-border bg-card/50 shrink-0 border-b px-6 pt-5 pb-4">
          <DialogHeader className="mb-3.5 text-start">
            <DialogTitle className="flex items-center gap-2 text-base font-semibold">
              <Sparkles className="text-primary h-4.5 w-4.5 shrink-0" />
              Share a {terms.collection_singular}
            </DialogTitle>
            <DialogDescription className="sr-only">
              Preview a permission-filtered {terms.collection_singular.toLowerCase()} for your{" "}
              {terms.group_singular} and optionally pin it to Home screens.
            </DialogDescription>
          </DialogHeader>
          <WizardStepper
            steps={shelfSteps}
            currentStep={step}
            allowJumpAll={false}
            maxReachedStep={maxStep}
            onSelectStep={(idx) => {
              if (idx < step && step !== 2) setStep(idx);
            }}
          />
        </div>

        <div className="overlay-scroll min-h-0 flex-1 overflow-y-auto px-6 py-5">
          {loadingInit ? (
            <div className="text-muted-foreground flex items-center justify-center gap-2 py-12 text-sm">
              <Loader2 className="h-4 w-4 animate-spin" />
              Loading your {terms.collection_plural.toLowerCase()}...
            </div>
          ) : collections.length === 0 ? (
            <div className="border-border bg-surface/50 text-muted-foreground rounded-xl border p-6 text-center text-sm">
              Create a {terms.collection_singular.toLowerCase()} in Silo first, then come back here
              to preview and share it with your {terms.group_singular}.
            </div>
          ) : step === 0 ? (
            <div className="flex flex-col gap-5">
              {/* Source Collection */}
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="shelf-source-col">
                  Choose an existing {terms.collection_singular}
                </Label>
                <Select value={selectedSourceId} onValueChange={setSelectedSourceId}>
                  <SelectTrigger id="shelf-source-col">
                    <SelectValue
                      placeholder={`Pick a ${terms.collection_singular.toLowerCase()} to share`}
                    />
                  </SelectTrigger>
                  <SelectContent>
                    {collections.map((c) => (
                      <SelectItem key={c.source_collection_id} value={c.source_collection_id}>
                        {c.name} ({c.item_count} title{c.item_count === 1 ? "" : "s"})
                        {c.shared ? " · Already shared" : ""}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <p className="text-muted-foreground text-xs">
                  Restricted titles are automatically filtered out per profile — sharing never
                  bypasses content maturity caps or library rules.
                </p>
              </div>

              {/* Audience Scope */}
              <div className="flex flex-col gap-2">
                <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                  Who should see this {terms.collection_singular.toLowerCase()}?
                </Label>
                <div className="grid gap-2.5 sm:grid-cols-3">
                  <button
                    type="button"
                    aria-pressed={scopeKind === "bin"}
                    onClick={() => setScopeKind("bin")}
                    className={cn(
                      "flex flex-col gap-1 rounded-xl border p-3 text-start transition-colors",
                      scopeKind === "bin"
                        ? "border-primary bg-primary/10"
                        : "border-border bg-surface/50 hover:bg-surface-hover",
                    )}
                  >
                    <span className="flex items-center gap-1.5 text-sm font-semibold">
                      <Users className="text-primary h-3.5 w-3.5" />
                      Entire {terms.group_singular}
                    </span>
                    <span className="text-muted-foreground text-xs">
                      All profiles in {bin.name}
                    </span>
                  </button>

                  <button
                    type="button"
                    disabled={subGroups.length === 0}
                    aria-pressed={scopeKind === "sub_group"}
                    onClick={() => setScopeKind("sub_group")}
                    className={cn(
                      "flex flex-col gap-1 rounded-xl border p-3 text-start transition-colors disabled:cursor-not-allowed disabled:opacity-50",
                      scopeKind === "sub_group"
                        ? "border-primary bg-primary/10"
                        : "border-border bg-surface/50 hover:bg-surface-hover",
                    )}
                  >
                    <span className="flex items-center gap-1.5 text-sm font-semibold">
                      <FolderHeart className="text-primary h-3.5 w-3.5" />
                      {terms.subgroup_singular}
                    </span>
                    <span className="text-muted-foreground text-xs">
                      {subGroups.length > 0
                        ? `e.g. Guests or VIP ${terms.subgroup_singular}`
                        : `No ${terms.subgroup_plural} yet`}
                    </span>
                  </button>

                  <button
                    type="button"
                    aria-pressed={scopeKind === "profile"}
                    onClick={() => setScopeKind("profile")}
                    className={cn(
                      "flex flex-col gap-1 rounded-xl border p-3 text-start transition-colors",
                      scopeKind === "profile"
                        ? "border-primary bg-primary/10"
                        : "border-border bg-surface/50 hover:bg-surface-hover",
                    )}
                  >
                    <span className="flex items-center gap-1.5 text-sm font-semibold">
                      <LayoutTemplate className="text-primary h-3.5 w-3.5" />
                      Specific Profiles
                    </span>
                    <span className="text-muted-foreground text-xs">
                      Pick individual members or profiles
                    </span>
                  </button>
                </div>
              </div>

              {scopeKind === "sub_group" && subGroups.length > 0 && (
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="shelf-sub-group">Target {terms.subgroup_singular}</Label>
                  <Select value={targetGroupId} onValueChange={setTargetGroupId}>
                    <SelectTrigger id="shelf-sub-group">
                      <SelectValue placeholder={`Choose a ${terms.subgroup_singular}`} />
                    </SelectTrigger>
                    <SelectContent>
                      {subGroups.map((sg) => (
                        <SelectItem key={sg.id} value={sg.id}>
                          {sg.name}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              )}

              {scopeKind === "profile" && (
                <div className="flex flex-col gap-2">
                  <Label>Select Target Profiles</Label>
                  <div className="border-border bg-surface/40 max-h-52 space-y-2 overflow-y-auto rounded-xl border p-3">
                    {profiles.map((opt) => {
                      const key = `${opt.user_id}:${opt.profile_id}`;
                      const checked = selectedProfileKeys.includes(key);
                      return (
                        <label
                          key={key}
                          className="hover:bg-surface-hover flex cursor-pointer items-center gap-2.5 rounded-lg px-2 py-1.5 text-sm"
                        >
                          <Checkbox
                            checked={checked}
                            onCheckedChange={() => toggleProfileKey(key)}
                          />
                          <span className="min-w-0 flex-1 truncate font-medium">
                            {formatProfileOptionLabel(opt)}
                          </span>
                          {opt.max_content_rating && (
                            <Badge variant="outline" className="text-[0.65rem]">
                              Cap: {opt.max_content_rating}
                            </Badge>
                          )}
                        </label>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>
          ) : step === 1 ? (
            <div className="flex flex-col gap-4">
              {/* Pin to Home Toggle (left-aligned switch next to label!) */}
              {canHomeSections && (
                <div className="border-border bg-surface/50 flex flex-col gap-2 rounded-xl border p-3.5">
                  <div className="flex items-start gap-3">
                    <Switch
                      id="shelf-pin-home"
                      checked={allowHomeLayout && pinToHome}
                      disabled={!allowHomeLayout}
                      onCheckedChange={(v) => setPinToHome(v)}
                    />
                    <div className="min-w-0 flex-1">
                      <Label htmlFor="shelf-pin-home" className="cursor-pointer font-semibold">
                        Pin this {terms.collection_singular.toLowerCase()} onto their Home Screen
                      </Label>
                      <p className="text-muted-foreground mt-0.5 text-xs">
                        {allowHomeLayout
                          ? `Adds this ${terms.collection_singular.toLowerCase()} row onto the matching Home layout while keeping each person's unrelated personal rows intact.`
                          : `Home Screen layout controls are disabled for this ${terms.group_singular}; this ${terms.collection_singular.toLowerCase()} will share in ${terms.collection_plural} only.`}
                      </p>
                    </div>
                  </div>
                  {preview && preview.custom_layout_affected > 0 && pinToHome && (
                    <div className="border-warning/30 bg-warning/8 text-warning-label flex items-start gap-2 rounded-lg border px-3 py-2 text-xs">
                      <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                      <span>
                        {preview.custom_layout_affected} profile
                        {preview.custom_layout_affected === 1 ? "" : "s"} already have a custom or
                        applied Home arrangement — pinning appends{" "}
                        <strong>{preview.collection_title}</strong> without deleting their existing
                        personal rows.
                      </span>
                    </div>
                  )}
                  {preview?.active_schedule_name && pinToHome && (
                    <div className="border-info/30 bg-info/8 text-info-label flex items-start gap-2 rounded-lg border px-3 py-2 text-xs">
                      <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                      <span>
                        Scheduled Home layout <strong>{preview.active_schedule_name}</strong> is
                        currently active; the shelf will also be saved onto the target layout.
                      </span>
                    </div>
                  )}
                </div>
              )}

              {!canCatalogRead && (
                <div className="border-border bg-surface/50 text-muted-foreground flex items-start gap-2 rounded-xl border p-3.5 text-xs">
                  <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <span>
                    Per-title catalog filtering preview is hidden because the API key does not
                    include <code className="font-mono">admin:users:catalog:read</code>. Silo will
                    still enforce each profile&apos;s rating and library limits when syncing.
                  </span>
                </div>
              )}

              {canCatalogRead && previewError && (
                <ErrorBanner message={previewError} onRetry={() => void loadPreview()} />
              )}

              {canCatalogRead && previewLoading && !preview ? (
                <div className="text-muted-foreground flex items-center justify-center gap-2 py-10 text-sm">
                  <Loader2 className="h-4 w-4 animate-spin" />
                  Building permission-filtered preview for each person...
                </div>
              ) : canCatalogRead && preview ? (
                <div className="space-y-3">
                  <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="font-semibold">
                      Per-Person Preview · {preview.collection_title} ({preview.total_items} source
                      title{preview.total_items === 1 ? "" : "s"})
                    </span>
                    <div className="flex items-center gap-2">
                      <Badge variant="secondary" className="tabular-nums">
                        {preview.total_recipients} recipient
                        {preview.total_recipients === 1 ? "" : "s"}
                      </Badge>
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        disabled={previewLoading}
                        onClick={() => void loadPreview()}
                      >
                        <RefreshCw
                          className={`h-3 w-3 ${previewLoading ? "animate-spin" : ""}`}
                        />
                        Refresh
                      </Button>
                    </div>
                  </div>

                  {(preview.affected_people ?? []).length === 0 ? (
                    <div className="border-border bg-surface/40 text-muted-foreground rounded-xl border p-4 text-center text-xs">
                      No other recipient profiles match this audience (your own source profile is
                      skipped automatically).
                    </div>
                  ) : (
                    <div className="space-y-2.5">
                      {(preview.affected_people ?? []).map((person) => (
                        <div
                          key={`${person.user_id}:${person.profile_id}`}
                          className="border-border bg-surface/50 space-y-2 rounded-xl border p-3.5 text-xs"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-sm font-semibold">{person.display_name}</span>
                              {person.is_child && (
                                <Badge variant="info" className="text-[0.65rem]">
                                  Restricted profile
                                </Badge>
                              )}
                              {person.max_content_rating && (
                                <Badge variant="outline" className="text-[0.65rem]">
                                  Max {person.max_content_rating}
                                </Badge>
                              )}
                            </div>
                            <div className="flex items-center gap-1.5 tabular-nums">
                              <Badge variant="success" className="text-[0.65rem]">
                                {person.included_count} confirmed
                              </Badge>
                              {(person.unverified_count ?? 0) > 0 && (
                                <Badge variant="outline" className="text-[0.65rem]">
                                  {person.unverified_count} checked when shared
                                </Badge>
                              )}
                              {person.skipped_count > 0 && (
                                <Badge variant="warning" className="text-[0.65rem]">
                                  {person.skipped_count} skipped
                                </Badge>
                              )}
                            </div>
                          </div>

                          {(person.unverified_count ?? 0) > 0 && (
                            <p className="text-muted-foreground">
                              Availability for these titles could not be confirmed in this preview.
                              Sharing will check access for this profile and report the result.
                            </p>
                          )}
                          {(person.skipped_reasons ?? []).length > 0 && (
                            <p className="text-warning-label flex items-center gap-1.5">
                              <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                              <span>Filtered out: {(person.skipped_reasons ?? []).join(" · ")}</span>
                            </p>
                          )}

                          {person.home_layout_note && (
                            <p className="text-muted-foreground">{person.home_layout_note}</p>
                          )}

                          {pinToHome && (person.home_rows_after ?? []).length > 0 && (
                            <div className="flex flex-wrap items-center gap-1 pt-0.5">
                              <span className="text-muted-foreground me-1 text-[0.68rem]">
                                Home rows after:
                              </span>
                              {(person.home_rows_after ?? []).slice(0, 6).map((rowTitle) => (
                                <Badge
                                  key={rowTitle}
                                  variant={
                                    rowTitle.toLowerCase() ===
                                    preview.collection_title.toLowerCase()
                                      ? "default"
                                      : "outline"
                                  }
                                  className="px-1.5 py-0 text-[0.65rem]"
                                >
                                  {rowTitle}
                                </Badge>
                              ))}
                            </div>
                          )}
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              ) : null}
            </div>
          ) : shareResult ? (
            <div className="flex flex-col gap-4">
              <div
                className={cn(
                  "flex items-start gap-3 rounded-xl border p-4 text-sm",
                  shareResult.partial_failure
                    ? "border-warning/40 bg-warning/10"
                    : "border-emerald-500/30 bg-emerald-500/8",
                )}
              >
                {shareResult.partial_failure ? (
                  <AlertTriangle className="text-warning-label mt-0.5 h-5 w-5 shrink-0" />
                ) : (
                  <CheckCircle2 className="mt-0.5 h-5 w-5 shrink-0 text-emerald-400" />
                )}
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="font-semibold">
                    {shareResult.partial_failure
                      ? `Shared "${shareResult.collection_title}" with partial sync issues`
                      : `Shared "${shareResult.collection_title}" successfully`}
                  </div>
                  <p className="text-muted-foreground text-xs">
                    {shareResult.synced_count} synced · {shareResult.failed_count} failed
                    {shareResult.pin_to_home
                      ? ` · Pinned on Home for ${shareResult.home_applied_count} profile(s)`
                      : ""}
                  </p>
                </div>
                {shareResult.partial_failure && shareResult.retry_collection_id && (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={retryingSync}
                    onClick={() => void handleRetrySync()}
                  >
                    {retryingSync ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <RotateCcw className="h-3.5 w-3.5" />
                    )}
                    Retry Failed Mirrors
                  </Button>
                )}
              </div>

              <div className="space-y-2">
                {(shareResult.recipients ?? []).map((rec) => (
                  <div
                    key={`${rec.user_id}:${rec.profile_id}`}
                    className="border-border bg-surface/50 flex flex-col gap-1.5 rounded-xl border p-3 text-xs sm:flex-row sm:items-center sm:justify-between"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-semibold">{rec.display_name}</span>
                        {rec.mirror_ok ? (
                          <Badge variant="success" className="text-[0.65rem]">
                            <CheckCircle2 className="h-3 w-3" />
                            {rec.synced_items} synced
                          </Badge>
                        ) : (
                          <Badge variant="dangerSoft" className="text-[0.65rem]">
                            <XCircle className="h-3 w-3" />
                            Sync failed
                          </Badge>
                        )}
                        {rec.skipped_items > 0 && (
                          <Badge variant="warning" className="text-[0.65rem]">
                            {rec.skipped_items} filtered
                          </Badge>
                        )}
                        {shareResult.pin_to_home && (
                          <Badge
                            variant={rec.home_pinned ? "info" : "outline"}
                            className="text-[0.65rem]"
                          >
                            {rec.home_pinned ? "Pinned on Home" : "Home not updated"}
                          </Badge>
                        )}
                      </div>
                      {rec.mirror_error && (
                        <p className="text-destructive text-[0.72rem]">{rec.mirror_error}</p>
                      )}
                      {rec.home_error && (
                        <p className="text-warning-label text-[0.72rem]">{rec.home_error}</p>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          ) : null}
        </div>

        <DialogFooter className="border-border bg-card/40 shrink-0 border-t px-6 py-4">
          {step === 0 && (
            <>
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                Cancel
              </Button>
              <Button
                type="button"
                disabled={!step1Valid || loadingInit}
                onClick={() => {
                  setStep(1);
                  setMaxStep(1);
                }}
              >
                Preview Per-Person {terms.collection_singular}
              </Button>
            </>
          )}
          {step === 1 && (
            <>
              <Button
                type="button"
                variant="outline"
                disabled={sharing}
                onClick={() => setStep(0)}
              >
                Back
              </Button>
              <Button
                type="button"
                disabled={sharing || previewLoading || !preview}
                onClick={() => void handleShareNow()}
              >
                {sharing ? (
                  <>
                    <Loader2 className="h-4 w-4 animate-spin" />
                    Sharing...
                  </>
                ) : pinToHome && allowHomeLayout ? (
                  "Share & Pin to Home"
                ) : (
                  `Share ${terms.collection_singular}`
                )}
              </Button>
            </>
          )}
          {step === 2 && (
            <Button type="button" onClick={() => onOpenChange(false)}>
              Done
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
