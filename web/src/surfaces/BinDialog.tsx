import {
  AlertTriangle,
  Check,
  Layers,
  Loader2,
  Plus,
  Search,
  Shield,
  Users,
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
import { formatBudgetMode, formatLimit, formatQuality } from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  AccessGroup,
  AdminUser,
  BinInput,
  BinSummary,
  BinTemplate,
  BudgetMode,
  ManagerRole,
} from "@/types";

const NO_TEMPLATE = "__none__";

const DORMANT_DAY_PRESETS: ReadonlyArray<number> = [30, 60, 90];

type EditableBinSummary = BinSummary & {
  manager_roles?: Record<string, ManagerRole> | null;
};

function normalizeManagerRoles(
  ids: number[],
  source?: Record<string, ManagerRole> | null,
): Record<string, ManagerRole> {
  const roles: Record<string, ManagerRole> = {};
  for (const uid of ids) {
    roles[String(uid)] = source?.[String(uid)] === "helper" ? "helper" : "manager";
  }
  if (ids.length > 0 && !ids.some((uid) => roles[String(uid)] === "manager")) {
    roles[String(ids[0])] = "manager";
  }
  return roles;
}

interface BinDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  editingBin: EditableBinSummary | null;
  templates: BinTemplate[];
  initialTemplate?: BinTemplate | null;
  topLevelGroups: AccessGroup[];
  candidateUsers: AdminUser[];
  usedGroupIds: Set<number>;
  onSaved: () => Promise<void> | void;
  onRequestNewTemplate?: () => void;
}

export function BinDialog({
  open,
  onOpenChange,
  editingBin,
  templates,
  initialTemplate,
  topLevelGroups,
  candidateUsers,
  usedGroupIds,
  onSaved,
  onRequestNewTemplate,
}: BinDialogProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const isEdit = Boolean(editingBin);

  const wizardSteps = useMemo<ReadonlyArray<WizardStepDef>>(
    () => [
      {
        id: "basics-group",
        title: "Basics & Group",
        subtitle: `Name this ${terms.group_singular} and link it to a Silo Access Group.`,
      },
      {
        id: "capacity-team",
        title: "Capacity & Team",
        subtitle: `Set account caps and choose ${terms.manager_role}s or day-to-day ${terms.helper_role}s.`,
      },
      {
        id: "capabilities-review",
        title: "Capabilities & Review",
        subtitle: `Choose what ${terms.manager_role}s can control and confirm setup.`,
      },
    ],
    [terms.group_singular, terms.helper_role, terms.manager_role],
  );

  const [currentStep, setCurrentStep] = useState(0);
  const [maxReachedStep, setMaxReachedStep] = useState(0);

  const [selectedTemplateId, setSelectedTemplateId] = useState<string>(NO_TEMPLATE);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [accessGroupId, setAccessGroupId] = useState("");
  const [maxAccounts, setMaxAccounts] = useState("8");
  const [budgetMode, setBudgetMode] = useState<BudgetMode>("oversubscribed");
  const [managerIds, setManagerIds] = useState<number[]>([]);
  const [managerRoles, setManagerRoles] = useState<Record<string, ManagerRole>>({});
  const [managerSearch, setManagerSearch] = useState("");

  const [allowSubBins, setAllowSubBins] = useState(true);
  const [allowSharedCollections, setAllowSharedCollections] = useState(true);
  const [allowHomeLayout, setAllowHomeLayout] = useState(true);
  const [autoApplyHomeLayout, setAutoApplyHomeLayout] = useState(false);
  const [allowStopStreams, setAllowStopStreams] = useState(true);
  const [allowRequestModeration, setAllowRequestModeration] = useState(true);
  const [allowInsights, setAllowInsights] = useState(true);
  const [dormantEnabled, setDormantEnabled] = useState(false);
  const [dormantDaysInput, setDormantDaysInput] = useState("60");

  const [saving, setSaving] = useState(false);
  const prevOpenRef = useRef(false);
  const rolesTouchedRef = useRef(false);
  const bodyRef = useRef<HTMLDivElement | null>(null);

  function applyTemplateFields(tpl: BinTemplate) {
    setSelectedTemplateId(tpl.id);
    setDescription(tpl.description || "");
    setMaxAccounts(String(tpl.max_accounts || 8));
    setBudgetMode(tpl.budget_mode === "strict_seats" ? "strict_seats" : "oversubscribed");
    setAllowSubBins(tpl.allow_sub_bins);
    setAllowSharedCollections(tpl.allow_shared_collections);
    setAllowHomeLayout(tpl.allow_home_layout);
    setAutoApplyHomeLayout(tpl.allow_home_layout && tpl.auto_apply_home_layout);
    setAllowStopStreams(tpl.allow_stop_streams);
    setAllowRequestModeration(tpl.allow_request_moderation);
    setAllowInsights(tpl.allow_insights !== false);
    const tplDormant = tpl.dormant_auto_disable_days ?? 0;
    setDormantEnabled(tplDormant > 0);
    setDormantDaysInput(String(tplDormant > 0 ? tplDormant : 60));
  }

  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    prevOpenRef.current = open;
    if (!open || wasOpen) return;

    setCurrentStep(0);
    setMaxReachedStep(0);
    setManagerSearch("");
    rolesTouchedRef.current = false;

    if (editingBin) {
      const initialIds = [...(editingBin.manager_user_ids ?? [])];
      const initialDormant = editingBin.dormant_auto_disable_days ?? 0;
      setSelectedTemplateId(editingBin.template_id || NO_TEMPLATE);
      setName(editingBin.name);
      setDescription(editingBin.description || "");
      setAccessGroupId(String(editingBin.access_group_id));
      setMaxAccounts(String(editingBin.max_accounts || 8));
      setBudgetMode(
        editingBin.budget_mode === "strict_seats" ? "strict_seats" : "oversubscribed",
      );
      setManagerIds(initialIds);
      setManagerRoles(normalizeManagerRoles(initialIds, editingBin.manager_roles));
      setAllowSubBins(editingBin.allow_sub_bins);
      setAllowSharedCollections(editingBin.allow_shared_collections);
      setAllowHomeLayout(editingBin.allow_home_layout);
      setAutoApplyHomeLayout(editingBin.auto_apply_home_layout);
      setAllowStopStreams(editingBin.allow_stop_streams);
      setAllowRequestModeration(editingBin.allow_request_moderation);
      setAllowInsights(editingBin.allow_insights !== false);
      setDormantEnabled(initialDormant > 0);
      setDormantDaysInput(String(initialDormant > 0 ? initialDormant : 60));
    } else {
      const firstAvailable = topLevelGroups.find((g) => !usedGroupIds.has(Number(g.id)));
      setName("");
      setAccessGroupId(firstAvailable ? firstAvailable.id : "");
      setManagerIds([]);
      setManagerRoles({});
      if (initialTemplate) {
        applyTemplateFields(initialTemplate);
      } else {
        setSelectedTemplateId(NO_TEMPLATE);
        setDescription("");
        setMaxAccounts("8");
        setBudgetMode("oversubscribed");
        setAllowSubBins(true);
        setAllowSharedCollections(true);
        setAllowHomeLayout(true);
        setAutoApplyHomeLayout(false);
        setAllowStopStreams(true);
        setAllowRequestModeration(true);
        setAllowInsights(true);
        setDormantEnabled(false);
        setDormantDaysInput("60");
      }
    }
  }, [open, editingBin, initialTemplate, topLevelGroups, usedGroupIds]);

  // Hydrate manager_roles from full Bin overview when BinSummary omits it.
  useEffect(() => {
    if (!open || !editingBin || editingBin.manager_roles != null) return;
    let cancelled = false;
    api
      .getBinOverview(editingBin.id)
      .then((overview) => {
        if (cancelled || rolesTouchedRef.current) return;
        const remoteRoles = overview.bin?.manager_roles;
        if (!remoteRoles) return;
        const ids = editingBin.manager_user_ids ?? [];
        setManagerRoles(normalizeManagerRoles(ids, remoteRoles));
      })
      .catch(() => {
        // Fallback silently to default "manager" roles.
      });
    return () => {
      cancelled = true;
    };
  }, [open, editingBin]);

  useEffect(() => {
    bodyRef.current?.scrollTo({ top: 0 });
  }, [currentStep]);

  const activeTemplate = useMemo(
    () =>
      selectedTemplateId !== NO_TEMPLATE
        ? templates.find((t) => t.id === selectedTemplateId) ??
          (initialTemplate?.id === selectedTemplateId ? initialTemplate : null)
        : null,
    [selectedTemplateId, templates, initialTemplate],
  );

  const selectedGroup = useMemo(
    () => topLevelGroups.find((g) => g.id === accessGroupId) ?? null,
    [topLevelGroups, accessGroupId],
  );

  const advisoryMismatch = useMemo(() => {
    if (!activeTemplate || !selectedGroup) return null;
    const recStreams = activeTemplate.recommended_group_max_streams ?? 0;
    const recTx = activeTemplate.recommended_group_max_transcodes ?? 0;
    if (recStreams === 0 && recTx === 0) return null;
    const streamsDiff = recStreams > 0 && selectedGroup.group_max_streams !== recStreams;
    const txDiff = recTx > 0 && selectedGroup.group_max_transcodes !== recTx;
    if (!streamsDiff && !txDiff) return null;
    return {
      expected: `${recStreams > 0 ? `${recStreams} str` : "any str"} / ${recTx > 0 ? `${recTx} tx` : "any tx"}`,
      actual: `${formatLimit(selectedGroup.group_max_streams, "str")} / ${formatLimit(selectedGroup.group_max_transcodes, "tx")}`,
    };
  }, [activeTemplate, selectedGroup]);

  const filteredUsers = useMemo(() => {
    const q = managerSearch.trim().toLowerCase();
    const sorted = [...candidateUsers].sort((a, b) => {
      const aSelected = managerIds.includes(Number(a.id)) ? 0 : 1;
      const bSelected = managerIds.includes(Number(b.id)) ? 0 : 1;
      if (aSelected !== bSelected) return aSelected - bSelected;
      return a.username.localeCompare(b.username);
    });
    if (!q) return sorted;
    return sorted.filter(
      (u) =>
        u.username.toLowerCase().includes(q) ||
        (u.email && u.email.toLowerCase().includes(q)),
    );
  }, [candidateUsers, managerSearch, managerIds]);

  const fullManagerCount = useMemo(
    () =>
      managerIds.filter((id) => (managerRoles[String(id)] ?? "manager") === "manager").length,
    [managerIds, managerRoles],
  );

  const helperCount = managerIds.length - fullManagerCount;

  const parsedMaxAccounts = Number.parseInt(maxAccounts, 10);
  const parsedDormantDays = dormantEnabled ? Number.parseInt(dormantDaysInput, 10) : 0;
  const dormantDaysValid =
    !dormantEnabled ||
    (Number.isFinite(parsedDormantDays) && parsedDormantDays >= 7 && parsedDormantDays <= 365);

  const step1Valid = name.trim().length > 0 && Number(accessGroupId) > 0;
  const step2Valid =
    Number.isFinite(parsedMaxAccounts) &&
    parsedMaxAccounts >= 1 &&
    (managerIds.length === 0 || fullManagerCount >= 1);
  const step3Valid = dormantDaysValid;
  const canSubmitAll = step1Valid && step2Valid && step3Valid;

  const enabledCapabilityPills = useMemo(() => {
    const items: string[] = [];
    if (allowSubBins) items.push(terms.subgroup_plural);
    if (allowSharedCollections) items.push(terms.collection_plural);
    if (allowHomeLayout) items.push("Default Home");
    if (allowHomeLayout && autoApplyHomeLayout) items.push("Auto-Apply Home");
    if (allowStopStreams) items.push("Stop Streams");
    if (allowRequestModeration) items.push("Request Moderation");
    if (allowInsights) items.push(`${terms.insights} & Activity`);
    if (dormantEnabled && Number.isFinite(parsedDormantDays) && parsedDormantDays >= 7) {
      items.push(`Dormant Cleanup (${parsedDormantDays}d)`);
    }
    return items;
  }, [
    allowSubBins,
    allowSharedCollections,
    allowHomeLayout,
    autoApplyHomeLayout,
    allowStopStreams,
    allowRequestModeration,
    allowInsights,
    dormantEnabled,
    parsedDormantDays,
    terms.subgroup_plural,
    terms.collection_plural,
    terms.insights,
  ]);

  function toggleManager(uid: number) {
    rolesTouchedRef.current = true;
    const isRemoving = managerIds.includes(uid);
    if (isRemoving) {
      const nextIds = managerIds.filter((id) => id !== uid);
      const nextRoles: Record<string, ManagerRole> = {};
      for (const id of nextIds) {
        nextRoles[String(id)] = managerRoles[String(id)] === "helper" ? "helper" : "manager";
      }
      if (nextIds.length > 0 && !nextIds.some((id) => nextRoles[String(id)] === "manager")) {
        nextRoles[String(nextIds[0])] = "manager";
        toast.info(
          `Promoted a remaining member to ${terms.manager_role} so this ${terms.group_singular} keeps at least one ${terms.manager_role}.`,
        );
      }
      setManagerIds(nextIds);
      setManagerRoles(nextRoles);
    } else {
      setManagerIds([...managerIds, uid]);
      setManagerRoles((prev) => ({
        ...prev,
        [String(uid)]: "manager",
      }));
    }
  }

  function handleRoleChange(uid: number, nextRole: ManagerRole) {
    const currentRole: ManagerRole = managerRoles[String(uid)] === "helper" ? "helper" : "manager";
    if (currentRole === nextRole) return;
    if (nextRole === "helper" && currentRole === "manager" && fullManagerCount <= 1) {
      toast.warning(`Keep at least one ${terms.manager_role} when team roles are assigned.`);
      return;
    }
    rolesTouchedRef.current = true;
    setManagerRoles((prev) => ({
      ...prev,
      [String(uid)]: nextRole,
    }));
  }

  function handleTemplateChange(value: string) {
    setSelectedTemplateId(value);
    if (value === NO_TEMPLATE) return;
    const tpl = templates.find((t) => t.id === value);
    if (tpl) {
      applyTemplateFields(tpl);
      toast.success(`Loaded template "${tpl.name}".`);
    }
  }

  function validateStep(stepIndex: number): boolean {
    if (stepIndex === 0) {
      if (!name.trim()) {
        toast.error("Bin name is required.");
        return false;
      }
      const groupNum = Number(accessGroupId);
      if (!groupNum || groupNum <= 0) {
        toast.error("Select a top-level Silo Access Group for this Bin.");
        return false;
      }
      return true;
    }
    if (stepIndex === 1) {
      if (!Number.isFinite(parsedMaxAccounts) || parsedMaxAccounts < 1) {
        toast.error("Max Accounts must be at least 1.");
        return false;
      }
      if (managerIds.length > 0 && fullManagerCount < 1) {
        toast.error(`Keep at least one ${terms.manager_role} when team roles are assigned.`);
        return false;
      }
      return true;
    }
    if (stepIndex === 2) {
      if (!dormantDaysValid) {
        toast.error("Dormant auto-disable threshold must be between 7 and 365 days.");
        return false;
      }
      return true;
    }
    return true;
  }

  function handleNext() {
    if (!validateStep(currentStep)) return;
    const next = Math.min(currentStep + 1, wizardSteps.length - 1);
    setCurrentStep(next);
    setMaxReachedStep((prev) => Math.max(prev, next));
  }

  function handleBack() {
    setCurrentStep((prev) => Math.max(0, prev - 1));
  }

  function handleSelectStep(targetStep: number) {
    if (targetStep === currentStep) return;
    if (isEdit || targetStep < currentStep) {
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

    const trimmedName = name.trim();
    const groupNum = Number(accessGroupId);

    const resolvedManagerRoles: Record<string, ManagerRole> = {};
    for (const uid of managerIds) {
      resolvedManagerRoles[String(uid)] =
        managerRoles[String(uid)] === "helper" ? "helper" : "manager";
    }
    if (managerIds.length > 0 && !Object.values(resolvedManagerRoles).includes("manager")) {
      toast.error(`Keep at least one ${terms.manager_role} when team roles are assigned.`);
      return;
    }

    setSaving(true);
    try {
      const resolvedTemplateId =
        selectedTemplateId !== NO_TEMPLATE ? selectedTemplateId : undefined;

      const payload: BinInput = {
        template_id: resolvedTemplateId,
        name: trimmedName,
        description: description.trim(),
        access_group_id: groupNum,
        manager_user_ids: managerIds,
        manager_roles: resolvedManagerRoles,
        max_accounts: Math.max(1, Number.parseInt(maxAccounts, 10) || 8),
        budget_mode: budgetMode,
        allow_sub_bins: allowSubBins,
        allow_shared_collections: allowSharedCollections,
        allow_home_layout: allowHomeLayout,
        allow_stop_streams: allowStopStreams,
        allow_request_moderation: allowRequestModeration,
        allow_insights: allowInsights,
        dormant_auto_disable_days: dormantEnabled ? parsedDormantDays : 0,
        auto_apply_home_layout: allowHomeLayout && autoApplyHomeLayout,
      };

      if (editingBin) {
        await api.updateBin(editingBin.id, payload);
        toast.success(`Updated Bin "${trimmedName}".`);
      } else {
        await api.createBin(payload);
        toast.success(`Created Bin "${trimmedName}".`);
      }
      onOpenChange(false);
      await onSaved();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save Bin."));
    } finally {
      setSaving(false);
    }
  }

  function handleFormSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (currentStep < wizardSteps.length - 1) {
      handleNext();
      return;
    }
    void submitForm();
  }

  const canAdvanceCurrent =
    currentStep === 0 ? step1Valid : currentStep === 1 ? step2Valid : canSubmitAll;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <div className="border-border bg-card/50 shrink-0 border-b px-6 pt-5 pb-4">
          <DialogHeader className="mb-3.5 text-start">
            <DialogTitle className="flex items-center gap-2 text-base font-semibold">
              <Layers className="text-primary h-4.5 w-4.5 shrink-0" />
              {editingBin
                ? `Edit ${terms.group_singular} — ${editingBin.name}`
                : `Create ${terms.group_singular}`}
            </DialogTitle>
            <DialogDescription className="sr-only">
              Configure a delegated Silo {terms.group_singular}, team roles, and enabled capabilities.
            </DialogDescription>
          </DialogHeader>
          <WizardStepper
            steps={wizardSteps}
            currentStep={currentStep}
            allowJumpAll={isEdit}
            maxReachedStep={maxReachedStep}
            onSelectStep={handleSelectStep}
          />
        </div>

        <form onSubmit={handleFormSubmit} className="flex min-h-0 flex-1 flex-col">
          <div ref={bodyRef} className="overlay-scroll min-h-0 flex-1 overflow-y-auto px-6 py-5">
            {/* STEP 1 · BASICS & GROUP */}
            {currentStep === 0 && (
              <div className="flex flex-col gap-5">
                {!isEdit && (templates.length > 0 || onRequestNewTemplate) && (
                  <div className="border-border bg-surface/50 flex flex-col gap-2.5 rounded-xl border p-4">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                        <Layers className="text-primary h-3.5 w-3.5" />
                        Quick-Start Template
                      </span>
                      {onRequestNewTemplate && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          className="h-6 px-2 text-xs"
                          onClick={() => {
                            onOpenChange(false);
                            onRequestNewTemplate();
                          }}
                        >
                          <Plus className="h-3 w-3" />
                          New Template
                        </Button>
                      )}
                    </div>

                    {templates.length > 0 ? (
                      <div className="flex flex-wrap gap-2">
                        <button
                          type="button"
                          aria-pressed={selectedTemplateId === NO_TEMPLATE}
                          onClick={() => handleTemplateChange(NO_TEMPLATE)}
                          className={cn(
                            "inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-all",
                            selectedTemplateId === NO_TEMPLATE
                              ? "border-primary bg-primary/12 text-foreground shadow-2xs"
                              : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                          )}
                        >
                          {selectedTemplateId === NO_TEMPLATE && (
                            <Check className="text-primary h-3 w-3" />
                          )}
                          <span>Custom</span>
                        </button>
                        {templates.map((tpl) => {
                          const active = selectedTemplateId === tpl.id;
                          const spec =
                            tpl.recommended_group_max_streams ||
                            tpl.recommended_group_max_transcodes
                              ? `${tpl.recommended_group_max_streams || "∞"}s/${tpl.recommended_group_max_transcodes || "∞"}t`
                              : null;
                          return (
                            <button
                              key={tpl.id}
                              type="button"
                              aria-pressed={active}
                              onClick={() => handleTemplateChange(tpl.id)}
                              className={cn(
                                "inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-all",
                                active
                                  ? "border-primary bg-primary/12 text-foreground shadow-2xs"
                                  : "border-border bg-background/60 text-muted-foreground hover:bg-accent hover:text-foreground",
                              )}
                            >
                              {active && <Check className="text-primary h-3 w-3" />}
                              <span>{tpl.name}</span>
                              <span className="text-muted-foreground text-[0.68rem] tabular-nums">
                                ({tpl.max_accounts} accts{spec ? ` · ${spec}` : ""})
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    ) : (
                      <p className="text-muted-foreground text-xs">
                        Save reusable presets as Bin Templates to spin up new Bins faster.
                      </p>
                    )}

                    {activeTemplate && (
                      <div className="flex flex-wrap items-center gap-1.5 text-[0.72rem]">
                        <Badge variant="info" className="px-1.5 py-0 text-[0.65rem]">
                          Pre-loaded: {activeTemplate.name}
                        </Badge>
                        <span className="text-muted-foreground">
                          Every field remains customizable in the steps ahead.
                        </span>
                      </div>
                    )}
                  </div>
                )}

                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="bin-name">Bin Name</Label>
                  <Input
                    id="bin-name"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder="e.g. Upstairs Group, Close Friends"
                    required
                  />
                </div>

                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="bin-desc">Description</Label>
                  <Textarea
                    id="bin-desc"
                    value={description}
                    onChange={(e) => setDescription(e.target.value)}
                    placeholder={`Optional description visible to ${terms.manager_role}s and ${terms.group_singular} members.`}
                    rows={2}
                  />
                </div>

                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="bin-group">Silo Access Group</Label>
                  <Select value={accessGroupId} onValueChange={setAccessGroupId}>
                    <SelectTrigger id="bin-group">
                      <SelectValue placeholder="Choose a top-level Silo Access Group" />
                    </SelectTrigger>
                    <SelectContent>
                      {topLevelGroups.map((g) => {
                        const gid = Number(g.id);
                        const taken =
                          usedGroupIds.has(gid) &&
                          (!editingBin || editingBin.access_group_id !== gid);
                        return (
                          <SelectItem key={g.id} value={g.id} disabled={taken}>
                            {g.name} ({formatLimit(g.group_max_streams, "str")} /{" "}
                            {formatLimit(g.group_max_transcodes, "tx")})
                            {taken ? " · Bound" : ""}
                          </SelectItem>
                        );
                      })}
                    </SelectContent>
                  </Select>

                  {selectedGroup ? (
                    <div className="border-border/80 bg-surface/60 mt-1 flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-xs">
                      <span className="text-muted-foreground font-medium">Pool ceiling:</span>
                      <Badge variant="secondary" className="tabular-nums">
                        {formatLimit(selectedGroup.group_max_streams, "streams")}
                      </Badge>
                      <Badge variant="secondary" className="tabular-nums">
                        {formatLimit(selectedGroup.group_max_transcodes, "transcodes")}
                      </Badge>
                      <Badge variant="outline">
                        Max {formatQuality(selectedGroup.max_playback_quality)}
                      </Badge>
                      <Badge variant="outline" className="tabular-nums">
                        Priority P{selectedGroup.stream_priority}
                      </Badge>
                    </div>
                  ) : (
                    <p className="text-muted-foreground text-xs">
                      Select an unbound top-level Silo Access Group to enforce this Bin&apos;s pool
                      ceilings.
                    </p>
                  )}

                  {advisoryMismatch && (
                    <p className="mt-1 flex items-start gap-1.5 text-xs text-amber-300">
                      <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                      <span>
                        Advisory: template expects {advisoryMismatch.expected}, selected group
                        allows {advisoryMismatch.actual}.
                      </span>
                    </p>
                  )}
                </div>
              </div>
            )}

            {/* STEP 2 · CAPACITY & TEAM */}
            {currentStep === 1 && (
              <div className="flex flex-col gap-5">
                <div className="flex flex-col gap-1.5">
                  <Label htmlFor="bin-max-accounts">Max Accounts</Label>
                  <Input
                    id="bin-max-accounts"
                    type="number"
                    min={1}
                    max={200}
                    value={maxAccounts}
                    onChange={(e) => setMaxAccounts(e.target.value)}
                    className="sm:max-w-[12rem]"
                  />
                  <p className="text-muted-foreground text-xs">
                    Maximum non-admin accounts a {terms.manager_role} can create or invite into this {terms.group_singular}.
                  </p>
                </div>

                <div className="flex flex-col gap-2">
                  <Label>Stream Budget Mode</Label>
                  <div
                    role="group"
                    aria-label="Stream Budget Mode"
                    className="grid gap-3 sm:grid-cols-2"
                  >
                    <button
                      type="button"
                      aria-pressed={budgetMode === "oversubscribed"}
                      onClick={() => setBudgetMode("oversubscribed")}
                      className={cn(
                        "flex flex-col gap-1.5 rounded-xl border p-3.5 text-start transition-all",
                        budgetMode === "oversubscribed"
                          ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                          : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                      )}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-sm font-semibold">Oversubscribed Pool</span>
                        <span
                          className={cn(
                            "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
                            budgetMode === "oversubscribed"
                              ? "border-primary bg-primary text-primary-foreground"
                              : "border-border",
                          )}
                        >
                          {budgetMode === "oversubscribed" && <Check className="h-2.5 w-2.5" />}
                        </span>
                      </div>
                      <p className="text-muted-foreground text-xs leading-relaxed">
                        Members share the Access Group pool; Silo enforces VIP priority and
                        eviction on contention.
                      </p>
                    </button>

                    <button
                      type="button"
                      aria-pressed={budgetMode === "strict_seats"}
                      onClick={() => setBudgetMode("strict_seats")}
                      className={cn(
                        "flex flex-col gap-1.5 rounded-xl border p-3.5 text-start transition-all",
                        budgetMode === "strict_seats"
                          ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                          : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                      )}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-sm font-semibold">Strict Seats</span>
                        <span
                          className={cn(
                            "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
                            budgetMode === "strict_seats"
                              ? "border-primary bg-primary text-primary-foreground"
                              : "border-border",
                          )}
                        >
                          {budgetMode === "strict_seats" && <Check className="h-2.5 w-2.5" />}
                        </span>
                      </div>
                      <p className="text-muted-foreground text-xs leading-relaxed">
                        Sum of per-member stream and transcode limits cannot exceed the Access
                        Group ceiling.
                      </p>
                    </button>
                  </div>
                </div>

                {/* Co-Manager picker */}
                <div className="flex flex-col gap-2.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <Label className="flex items-center gap-1.5">
                      <Users className="text-muted-foreground h-3.5 w-3.5" />
                      {terms.manager_role} &amp; {terms.helper_role} Roles
                    </Label>
                    <Badge variant="secondary" className="tabular-nums">
                      {managerIds.length === 0
                        ? "Admins only"
                        : `${fullManagerCount} ${terms.manager_role}${fullManagerCount === 1 ? "" : "s"}${helperCount > 0 ? ` · ${helperCount} ${terms.helper_role}${helperCount === 1 ? "" : "s"}` : ""}`}
                    </Badge>
                  </div>
                  <p className="text-muted-foreground text-xs leading-relaxed">
                    {terms.helper_role}s can approve requests/asks, pause/stop streams, grant +bonus &amp; {terms.reward.toLowerCase()}
                    {" "}minutes, and issue {terms.pass_plural.toLowerCase()} — without deleting members, {terms.subgroup_plural}, rules, or
                    webhooks.
                  </p>
                  <div className="relative">
                    <Search className="text-muted-foreground pointer-events-none absolute start-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2" />
                    <Input
                      value={managerSearch}
                      onChange={(e) => setManagerSearch(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") e.preventDefault();
                      }}
                      placeholder="Filter accounts by username or email..."
                      className="h-8 ps-8 text-xs"
                    />
                  </div>
                  <div className="border-border bg-card/50 overlay-scroll max-h-60 divide-y divide-border/60 overflow-y-auto rounded-xl border">
                    {filteredUsers.length === 0 ? (
                      <div className="text-muted-foreground px-3 py-6 text-center text-xs">
                        No matching Silo accounts.
                      </div>
                    ) : (
                      filteredUsers.map((u) => {
                        const uid = Number(u.id);
                        const checked = managerIds.includes(uid);
                        const isAdmin = u.role === "admin" || u.is_owner;
                        const role: ManagerRole =
                          managerRoles[String(uid)] === "helper" ? "helper" : "manager";
                        const isLastFullManager =
                          checked && role === "manager" && fullManagerCount <= 1;
                        const checkboxId = `bin-mgr-${u.id}`;
                        return (
                          <div
                            key={u.id}
                            className="hover:bg-accent/50 flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-sm transition-colors"
                          >
                            <label
                              htmlFor={checkboxId}
                              className="flex min-w-0 flex-1 cursor-pointer items-center gap-2.5"
                            >
                              <Checkbox
                                id={checkboxId}
                                checked={checked}
                                onCheckedChange={() => toggleManager(uid)}
                              />
                              <div className="min-w-0">
                                <div className="flex flex-wrap items-center gap-1.5">
                                  <span className="truncate font-medium">{u.username}</span>
                                  {isAdmin && (
                                    <Badge variant="info" className="px-1.5 py-0 text-[0.625rem]">
                                      <Shield className="h-2.5 w-2.5" />
                                      Admin
                                    </Badge>
                                  )}
                                  {!u.enabled && (
                                    <Badge
                                      variant="outline"
                                      className="px-1.5 py-0 text-[0.625rem]"
                                    >
                                      Disabled
                                    </Badge>
                                  )}
                                </div>
                                {u.email && (
                                  <div className="text-muted-foreground truncate text-xs">
                                    {u.email}
                                  </div>
                                )}
                              </div>
                            </label>

                            {checked && (
                              <div
                                className="border-border bg-background/80 inline-flex shrink-0 items-center rounded-md border p-0.5"
                                role="group"
                                aria-label={`Co-Manager role for ${u.username}`}
                              >
                                <button
                                  type="button"
                                  onClick={() => handleRoleChange(uid, "manager")}
                                  aria-pressed={role === "manager"}
                                  className={cn(
                                    "rounded px-2 py-0.5 text-[0.7rem] font-medium transition-colors",
                                    role === "manager"
                                      ? "bg-primary text-primary-foreground shadow-xs"
                                      : "text-muted-foreground hover:text-foreground",
                                  )}
                                >
                                  Full Manager
                                </button>
                                <button
                                  type="button"
                                  disabled={isLastFullManager}
                                  aria-pressed={role === "helper"}
                                  title={
                                    isLastFullManager
                                      ? "At least one Full Manager is required"
                                      : "Assign scoped Helper permissions"
                                  }
                                  onClick={() => handleRoleChange(uid, "helper")}
                                  className={cn(
                                    "rounded px-2 py-0.5 text-[0.7rem] font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-45",
                                    role === "helper"
                                      ? "bg-info/20 text-info-label shadow-xs"
                                      : "text-muted-foreground hover:text-foreground",
                                  )}
                                >
                                  Helper
                                </button>
                              </div>
                            )}
                          </div>
                        );
                      })
                    )}
                  </div>
                </div>
              </div>
            )}

            {/* STEP 3 · CAPABILITIES & REVIEW */}
            {currentStep === 2 && (
              <div className="flex flex-col gap-5">
                <div className="flex flex-col gap-2.5">
                  <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                    Delegated Capabilities
                  </Label>
                  <div className="border-border bg-surface/40 grid gap-3.5 rounded-xl border p-4 sm:grid-cols-2">
                    <CapabilityToggle
                      id="cap-subbins"
                      title={terms.subgroup_plural}
                      desc={`Create nested Access Groups clamped under this ${terms.group_singular}'s ceiling.`}
                      checked={hasCap("subgroups") && allowSubBins}
                      disabled={!hasCap("subgroups")}
                      missingScope={!hasCap("subgroups") ? "admin:access-groups:subgroups" : undefined}
                      onCheckedChange={setAllowSubBins}
                    />
                    <CapabilityToggle
                      id="cap-collections"
                      title={terms.collection_plural}
                      desc={`Curate and mirror ${terms.collection_plural.toLowerCase()} across ${terms.group_singular} member accounts.`}
                      checked={hasCap("collections") && allowSharedCollections}
                      disabled={!hasCap("collections")}
                      missingScope={!hasCap("collections") ? "admin:users:collections" : undefined}
                      onCheckedChange={setAllowSharedCollections}
                    />
                    <CapabilityToggle
                      id="cap-home"
                      title="Default Home Screen"
                      desc="Design and push recommended Home rows to members."
                      checked={hasCap("home_sections") && allowHomeLayout}
                      disabled={!hasCap("home_sections")}
                      missingScope={!hasCap("home_sections") ? "admin:users:sections" : undefined}
                      onCheckedChange={setAllowHomeLayout}
                    />
                    <CapabilityToggle
                      id="cap-auto-home"
                      title="Auto-Apply Home"
                      desc={`Automatically apply the ${terms.group_singular} Home layout to new members.`}
                      checked={hasCap("home_sections") && allowHomeLayout && autoApplyHomeLayout}
                      disabled={!hasCap("home_sections") || !allowHomeLayout}
                      missingScope={!hasCap("home_sections") ? "admin:users:sections" : undefined}
                      onCheckedChange={setAutoApplyHomeLayout}
                    />
                    <CapabilityToggle
                      id="cap-streams"
                      title="Stop Live Streams"
                      desc={`Allow ${terms.manager_role}s to message or stop active ${terms.group_singular} streams.`}
                      checked={hasCap("sessions_control") && allowStopStreams}
                      disabled={!hasCap("sessions_control")}
                      missingScope={!hasCap("sessions_control") ? "admin:sessions:control" : undefined}
                      onCheckedChange={setAllowStopStreams}
                    />
                    <CapabilityToggle
                      id="cap-requests"
                      title="Request Moderation"
                      desc={`Approve or decline media requests filed by ${terms.group_singular} members.`}
                      checked={hasCap("requests_moderate") && allowRequestModeration}
                      disabled={!hasCap("requests_moderate")}
                      missingScope={!hasCap("requests_moderate") ? "admin:requests:moderate" : undefined}
                      onCheckedChange={setAllowRequestModeration}
                    />
                    <CapabilityToggle
                      id="cap-insights"
                      title={`${terms.insights} & Activity`}
                      desc={`View ${terms.group_singular} watch-time analytics, hourly activity, and transcode ratios.`}
                      checked={hasCap("monitor_read") && allowInsights}
                      disabled={!hasCap("monitor_read")}
                      missingScope={!hasCap("monitor_read") ? "admin:monitor:read" : undefined}
                      onCheckedChange={setAllowInsights}
                    />
                    <div className="flex flex-col gap-2">
                      <div className="flex items-start gap-2.5">
                        <Switch
                          id="cap-dormant"
                          checked={dormantEnabled}
                          onCheckedChange={(checked) => {
                            setDormantEnabled(checked);
                            if (
                              checked &&
                              (!Number.isFinite(Number.parseInt(dormantDaysInput, 10)) ||
                                Number.parseInt(dormantDaysInput, 10) < 7)
                            ) {
                              setDormantDaysInput("60");
                            }
                          }}
                          className="mt-0.5 shrink-0"
                        />
                        <div className="flex flex-col gap-0.5">
                          <Label htmlFor="cap-dormant" className="cursor-pointer text-xs font-medium">
                            Dormant Auto-Disable Days
                          </Label>
                          <p className="text-muted-foreground text-[0.7rem] leading-snug">
                            Automatically disable inactive non-admin accounts after N days.
                          </p>
                        </div>
                      </div>

                      {dormantEnabled && (
                        <div className="flex flex-wrap items-center gap-1.5 ps-10">
                          {DORMANT_DAY_PRESETS.map((days) => {
                            const active = parsedDormantDays === days;
                            return (
                              <button
                                key={days}
                                type="button"
                                aria-pressed={active}
                                onClick={() => setDormantDaysInput(String(days))}
                                className={cn(
                                  "rounded-md border px-2 py-0.5 text-[0.7rem] font-medium transition-colors",
                                  active
                                    ? "border-primary bg-primary text-primary-foreground"
                                    : "border-border bg-background/70 text-muted-foreground hover:bg-accent hover:text-foreground",
                                )}
                              >
                                {days}d
                              </button>
                            );
                          })}
                          <div className="flex items-center gap-1">
                            <Input
                              id="cap-dormant-days"
                              type="number"
                              min={7}
                              max={365}
                              value={dormantDaysInput}
                              onChange={(e) => setDormantDaysInput(e.target.value)}
                              aria-label="Dormant auto-disable days"
                              className="h-7 w-16 px-2 text-xs tabular-nums"
                            />
                            <span className="text-muted-foreground text-[0.7rem]">days</span>
                          </div>
                          {!dormantDaysValid && (
                            <p className="text-destructive w-full text-[0.68rem]">
                              Enter between 7 and 365 days.
                            </p>
                          )}
                        </div>
                      )}
                    </div>
                  </div>
                </div>

                {/* Crisp Bottom Summary Card */}
                <div className="border-border bg-card/60 flex flex-col gap-3 rounded-xl border p-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      Bin Setup Summary
                    </span>
                    {activeTemplate && (
                      <Badge variant="info" className="text-[0.68rem]">
                        Template: {activeTemplate.name}
                      </Badge>
                    )}
                  </div>

                  <dl className="grid gap-3 text-xs sm:grid-cols-2">
                    <div className="flex flex-col gap-0.5">
                      <dt className="text-muted-foreground">Bin Name</dt>
                      <dd className="text-foreground font-semibold">
                        {name.trim() || "Untitled Bin"}
                      </dd>
                    </div>

                    <div className="flex flex-col gap-0.5">
                      <dt className="text-muted-foreground">Silo Access Group</dt>
                      <dd className="text-foreground font-semibold">
                        {selectedGroup ? (
                          <span>
                            {selectedGroup.name}{" "}
                            <span className="text-muted-foreground font-normal">
                              ({formatLimit(selectedGroup.group_max_streams, "str")} /{" "}
                              {formatLimit(selectedGroup.group_max_transcodes, "tx")})
                            </span>
                          </span>
                        ) : (
                          "Not selected"
                        )}
                      </dd>
                    </div>

                    <div className="flex flex-col gap-0.5">
                      <dt className="text-muted-foreground">Capacity &amp; Budget</dt>
                      <dd className="text-foreground font-semibold tabular-nums">
                        {Math.max(1, parsedMaxAccounts || 8)} max accounts ·{" "}
                        {formatBudgetMode(budgetMode)}
                      </dd>
                    </div>

                    <div className="flex flex-col gap-0.5">
                      <dt className="text-muted-foreground">
                        {terms.manager_role}s &amp; {terms.helper_role}s
                      </dt>
                      <dd className="text-foreground font-semibold tabular-nums">
                        {managerIds.length === 0
                          ? "Server Admins only"
                          : `${fullManagerCount} ${terms.manager_role}${fullManagerCount === 1 ? "" : "s"}${helperCount > 0 ? `, ${helperCount} ${terms.helper_role}${helperCount === 1 ? "" : "s"}` : ""}`}
                      </dd>
                    </div>
                  </dl>

                  <div className="border-border/70 flex flex-col gap-1.5 border-t pt-3">
                    <span className="text-muted-foreground text-[0.7rem] font-medium">
                      Enabled Capabilities ({enabledCapabilityPills.length})
                    </span>
                    {enabledCapabilityPills.length === 0 ? (
                      <span className="text-muted-foreground text-xs">
                        All optional capabilities disabled.
                      </span>
                    ) : (
                      <div className="flex flex-wrap gap-1.5">
                        {enabledCapabilityPills.map((cap) => (
                          <Badge key={cap} variant="secondary" className="text-[0.68rem]">
                            {cap}
                          </Badge>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              </div>
            )}
          </div>

          <WizardFooter
            currentStep={currentStep}
            totalSteps={wizardSteps.length}
            busy={saving}
            canAdvance={canAdvanceCurrent}
            submitLabel={isEdit ? "Save Changes" : `Create ${terms.group_singular}`}
            savingLabel={isEdit ? "Saving..." : `Creating ${terms.group_singular}...`}
            onCancel={() => onOpenChange(false)}
            onBack={handleBack}
            onNext={handleNext}
            extraAction={
              isEdit && currentStep < wizardSteps.length - 1 ? (
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={saving || !canSubmitAll}
                  onClick={() => void submitForm()}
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

function CapabilityToggle({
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
    <div className={cn("flex items-start gap-2.5", disabled && "opacity-65")}>
      <Switch
        id={id}
        checked={checked}
        disabled={disabled}
        onCheckedChange={onCheckedChange}
        className="mt-0.5 shrink-0"
      />
      <div className="flex flex-col gap-0.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <Label
            htmlFor={id}
            className={cn("text-xs font-medium", disabled ? "cursor-not-allowed" : "cursor-pointer")}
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
