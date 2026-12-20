import {
  ArrowDown,
  ArrowUp,
  CalendarRange,
  Copy,
  Eye,
  EyeOff,
  FolderHeart,
  Globe,
  LayoutTemplate,
  Lock,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Send,
  Shield,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  User,
  UserCircle,
  Users,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { PageHeader } from "@/components/page/PageHeader";
import {
  ConfirmActionDialog,
  EmptyPanel,
  ErrorBanner,
  LoadingView,
} from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import { formatDateWindow } from "@/lib/format";
import { GENERIC_TERMS, useTerms } from "@/lib/terminology";
import {
  formatHomeProfileScopeLabel,
  formatHomeProfileScopeShort,
  formatProfileOptionLabel,
  formatProfileShortLabel,
  isProfileCappedOrChild,
} from "@/lib/profiles";
import { cn } from "@/lib/utils";
import { SeasonalLayoutDialog } from "@/surfaces/bin/SeasonalLayoutDialog";
import { ShareShelfDialog } from "@/surfaces/bin/ShareShelfDialog";
import type {
  HomeApplyMode,
  HomeLayoutView,
  HomeProfileScope,
  HomeRowConfig,
  BinMemberProfileOption,
  BinOverview,
  ScheduledHomeLayout,
  ScopedHomeLayoutUpsertInput,
  ScopedHomeLayoutView,
} from "@/types";

interface BinHomeLayoutTabProps {
  overview: BinOverview;
  isAdmin: boolean;
  onRefresh: () => Promise<void> | void;
}

type HomeScopeKind = "sub_group" | "user" | "profile";

type ActiveScopeSelection =
  | { kind: "default" }
  | {
      kind: "saved";
      id: string;
      scope_kind: HomeScopeKind;
      target_group_id?: number;
      target_user_id?: number;
      target_profile_id?: string;
      target_label: string;
    }
  | {
      kind: "draft";
      scope_kind: HomeScopeKind;
      target_group_id?: number;
      target_user_id?: number;
      target_profile_id?: string;
      target_label: string;
    };

type PendingNavigationAction =
  | { type: "select"; selection: ActiveScopeSelection }
  | { type: "open-add-dialog" };

function sortAndReindexRows(input: HomeRowConfig[] | null | undefined): HomeRowConfig[] {
  return [...(input ?? [])]
    .sort((a, b) => a.position - b.position)
    .map((r, i) => ({ ...r, position: i }));
}

function stripScopePrefix(label: string, subgroupSingular?: string): string {
  const clean = (label || "").trim();
  const prefixes = [
    ...(subgroupSingular ? [`${subgroupSingular}:`] : []),
    `${GENERIC_TERMS.subgroup_singular}:`,
    "member:",
    "profile:",
  ];
  for (const p of prefixes) {
    if (clean.toLowerCase().startsWith(p.toLowerCase())) {
      return clean.slice(p.length).trim();
    }
  }
  return clean;
}

function formatScopeLabel(
  scopeKind: HomeScopeKind,
  label: string,
  subgroupSingular: string,
): string {
  const clean = stripScopePrefix(label, subgroupSingular);
  if (scopeKind === "sub_group") {
    return `${subgroupSingular}: ${clean || subgroupSingular}`;
  }
  if (scopeKind === "profile") {
    return `Profile: ${clean || "Profile"}`;
  }
  return `Member: ${clean || "Member"}`;
}

function findMatchingScope(
  scopedLayouts: ScopedHomeLayoutView[] | null | undefined,
  scopeKind: HomeScopeKind,
  targetGroupId?: number,
  targetUserId?: number,
  targetProfileId?: string,
): ScopedHomeLayoutView | undefined {
  return (scopedLayouts ?? []).find((s) => {
    if (s.scope_kind !== scopeKind) return false;
    if (scopeKind === "sub_group") return s.target_group_id === targetGroupId;
    if (scopeKind === "profile") {
      return (
        s.target_profile_id === targetProfileId &&
        (targetUserId === undefined || s.target_user_id === targetUserId)
      );
    }
    return s.target_user_id === targetUserId;
  });
}

function resolveScopeTargetLabel(
  scope: Pick<
    ScopedHomeLayoutView,
    "scope_kind" | "target_group_id" | "target_user_id" | "target_profile_id" | "target_label"
  >,
  subGroups: BinOverview["sub_groups"],
  members: BinOverview["members"],
  binProfiles: BinMemberProfileOption[],
  subgroupSingular: string,
): string {
  if (scope.target_label?.trim()) return scope.target_label.trim();
  if (scope.scope_kind === "sub_group" && scope.target_group_id !== undefined) {
    const sg = (subGroups ?? []).find((g) => Number(g.id) === scope.target_group_id);
    if (sg?.name) return sg.name;
    return `${subgroupSingular} #${scope.target_group_id}`;
  }
  if (scope.scope_kind === "profile") {
    const matchedProfile = binProfiles.find(
      (p) =>
        p.profile_id === scope.target_profile_id &&
        (scope.target_user_id === undefined || p.user_id === scope.target_user_id),
    );
    if (matchedProfile) return formatProfileShortLabel(matchedProfile);
    const m =
      scope.target_user_id !== undefined
        ? (members ?? []).find((u) => Number(u.id) === scope.target_user_id)
        : undefined;
    const userPart = m?.username ?? (scope.target_user_id ? `User #${scope.target_user_id}` : "");
    const profPart = scope.target_profile_id || "Profile";
    return userPart ? `${userPart} / ${profPart}` : profPart;
  }
  if (scope.scope_kind === "user" && scope.target_user_id !== undefined) {
    const m = (members ?? []).find((u) => Number(u.id) === scope.target_user_id);
    if (m?.username) return m.username;
    return `User #${scope.target_user_id}`;
  }
  return scope.scope_kind === "sub_group" ? subgroupSingular : "Member";
}

export function BinHomeLayoutTab({ overview, isAdmin, onRefresh }: BinHomeLayoutTabProps) {
  const { terms } = useTerms();
  const { bin } = overview;
  const subGroups = overview.sub_groups ?? [];
  const members = overview.members ?? [];
  const isHelper = overview.viewer_role === "helper";
  const readOnly = overview.read_only_profile || isHelper;
  const enabled = isAdmin || bin.allow_home_layout;

  const [layout, setLayout] = useState<HomeLayoutView | null>(null);
  const [binProfiles, setBinProfiles] = useState<BinMemberProfileOption[]>([]);
  const [profilesLoading, setProfilesLoading] = useState(false);
  const [activeScope, setActiveScope] = useState<ActiveScopeSelection>({ kind: "default" });
  const [rows, setRows] = useState<HomeRowConfig[]>([]);
  const [applyMode, setApplyMode] = useState<HomeApplyMode>("once");
  const [profileScope, setProfileScope] = useState<HomeProfileScope>("primary");
  const [autoApply, setAutoApply] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const [pickCollectionId, setPickCollectionId] = useState("");
  const [pickSectionId, setPickSectionId] = useState("");

  const [saving, setSaving] = useState(false);
  const [pushing, setPushing] = useState(false);
  const [dirty, setDirty] = useState(false);

  // Add Scoped Override dialog state
  const [addScopeDialogOpen, setAddScopeDialogOpen] = useState(false);
  const [addScopeKind, setAddScopeKind] = useState<HomeScopeKind>("sub_group");
  const [addTargetId, setAddTargetId] = useState("");

  // Remove Scoped Override & Discard Unsaved Changes confirm states
  const [removeOverrideOpen, setRemoveOverrideOpen] = useState(false);
  const [removingOverride, setRemovingOverride] = useState(false);
  const [pendingNavAction, setPendingNavAction] = useState<PendingNavigationAction | null>(null);

  // Scheduled Home Screen states
  const [scheduleDialogOpen, setScheduleDialogOpen] = useState(false);
  const [editingSchedule, setEditingSchedule] = useState<ScheduledHomeLayout | null>(null);
  const [deletingSchedule, setDeletingSchedule] = useState<ScheduledHomeLayout | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [busyScheduleId, setBusyScheduleId] = useState<string | null>(null);
  const [restoringDefault, setRestoringDefault] = useState(false);
  const [shareShelfOpen, setShareShelfOpen] = useState(false);

  const requestIdRef = useRef(0);
  const profilesRequestIdRef = useRef(0);
  const dirtyRef = useRef(false);
  dirtyRef.current = dirty;
  const activeScopeRef = useRef<ActiveScopeSelection>(activeScope);
  activeScopeRef.current = activeScope;

  const syncEditorForSelection = useCallback(
    (data: HomeLayoutView, selection: ActiveScopeSelection) => {
      if (selection.kind === "saved") {
        const found =
          (data.scoped_layouts ?? []).find((s) => s.id === selection.id) ??
          findMatchingScope(
            data.scoped_layouts,
            selection.scope_kind,
            selection.target_group_id,
            selection.target_user_id,
            selection.target_profile_id,
          );
        if (found) {
          setActiveScope({
            kind: "saved",
            id: found.id,
            scope_kind: found.scope_kind,
            target_group_id: found.target_group_id,
            target_user_id: found.target_user_id,
            target_profile_id: found.target_profile_id,
            target_label: found.target_label,
          });
          setRows(sortAndReindexRows(found.rows));
          setApplyMode(found.apply_mode ?? "once");
          setProfileScope(found.profile_scope ?? "primary");
          setAutoApply(found.auto_apply_new_member);
          setDirty(false);
          return;
        }
      } else if (selection.kind === "draft") {
        const matched = findMatchingScope(
          data.scoped_layouts,
          selection.scope_kind,
          selection.target_group_id,
          selection.target_user_id,
          selection.target_profile_id,
        );
        if (matched) {
          setActiveScope({
            kind: "saved",
            id: matched.id,
            scope_kind: matched.scope_kind,
            target_group_id: matched.target_group_id,
            target_user_id: matched.target_user_id,
            target_profile_id: matched.target_profile_id,
            target_label: matched.target_label,
          });
          setRows(sortAndReindexRows(matched.rows));
          setApplyMode(matched.apply_mode ?? "once");
          setProfileScope(matched.profile_scope ?? "primary");
          setAutoApply(matched.auto_apply_new_member);
          setDirty(false);
          return;
        }
      }

      setActiveScope({ kind: "default" });
      setRows(sortAndReindexRows(data.rows));
      setApplyMode(data.apply_mode ?? "once");
      setProfileScope(data.profile_scope ?? "primary");
      setAutoApply(data.auto_apply);
      setDirty(false);
    },
    [],
  );

  const applyLayoutView = useCallback(
    (data: HomeLayoutView, preserveUnsavedRows = false, targetSelection?: ActiveScopeSelection) => {
      setLayout(data);
      if (preserveUnsavedRows) return;
      syncEditorForSelection(data, targetSelection ?? activeScopeRef.current);
    },
    [syncEditorForSelection],
  );

  const loadLayout = useCallback(
    async (preserveUnsavedRows = false, targetSelection?: ActiveScopeSelection) => {
      const reqId = ++requestIdRef.current;
      setLoading(true);
      setError(null);
      try {
        const data = await api.getHomeLayout(bin.id);
        if (reqId !== requestIdRef.current) return;
        applyLayoutView(data, preserveUnsavedRows && dirtyRef.current, targetSelection);
      } catch (err) {
        if (reqId !== requestIdRef.current) return;
        setError(getErrorMessage(err, "Failed to load Default Home Screen."));
      } finally {
        if (reqId === requestIdRef.current) {
          setLoading(false);
        }
      }
    },
    [bin.id, applyLayoutView],
  );

  const loadBinProfiles = useCallback(async () => {
    const reqId = ++profilesRequestIdRef.current;
    setProfilesLoading(true);
    try {
      const items = await api.listBinMemberProfiles(bin.id);
      if (reqId !== profilesRequestIdRef.current) return;
      setBinProfiles(items);
    } catch {
      if (reqId !== profilesRequestIdRef.current) return;
      setBinProfiles([]);
    } finally {
      if (reqId === profilesRequestIdRef.current) {
        setProfilesLoading(false);
      }
    }
  }, [bin.id]);

  useEffect(() => {
    setLayout(null);
    setBinProfiles([]);
    setActiveScope({ kind: "default" });
    setRows([]);
    setApplyMode("once");
    setProfileScope("primary");
    setAutoApply(false);
    setDirty(false);
    setPendingNavAction(null);
    setAddScopeDialogOpen(false);
    setRemoveOverrideOpen(false);
    if (enabled) {
      void loadLayout(false);
      void loadBinProfiles();
    } else {
      setLoading(false);
      setProfilesLoading(false);
    }
    return () => {
      requestIdRef.current += 1;
      profilesRequestIdRef.current += 1;
    };
  }, [enabled, bin.id, loadLayout, loadBinProfiles]);

  const binCollections = layout?.bin_collections ?? [];
  const serverSections = layout?.server_sections ?? [];
  const schedules = layout?.schedules ?? [];
  const scopedLayouts = layout?.scoped_layouts ?? [];

  const baseDefaultRows = useMemo(() => {
    if (activeScope.kind === "default") return rows;
    return sortAndReindexRows(layout?.rows);
  }, [activeScope.kind, rows, layout?.rows]);

  const savedActiveScope = useMemo(() => {
    if (activeScope.kind !== "saved") return null;
    return scopedLayouts.find((s) => s.id === activeScope.id) ?? null;
  }, [activeScope, scopedLayouts]);

  const activeSchedule = useMemo(() => {
    if (!layout?.active_schedule_id) return null;
    return schedules.find((s) => s.id === layout.active_schedule_id) ?? null;
  }, [layout?.active_schedule_id, schedules]);

  // Filter out subgroups, Members & Profiles that already have a saved override
  const availableSubGroups = useMemo(() => {
    const usedIds = new Set<number>();
    for (const s of scopedLayouts) {
      if (s.scope_kind === "sub_group" && s.target_group_id !== undefined) {
        usedIds.add(s.target_group_id);
      }
    }
    return subGroups.filter((sg) => !usedIds.has(Number(sg.id)));
  }, [subGroups, scopedLayouts]);

  const availableMembers = useMemo(() => {
    const usedIds = new Set<number>();
    for (const s of scopedLayouts) {
      if (s.scope_kind === "user" && s.target_user_id !== undefined) {
        usedIds.add(s.target_user_id);
      }
    }
    return members.filter((m) => !usedIds.has(Number(m.id)));
  }, [members, scopedLayouts]);

  const availableProfiles = useMemo(() => {
    const usedCompositeKeys = new Set<string>();
    const usedProfileIds = new Set<string>();
    for (const s of scopedLayouts) {
      if (s.scope_kind === "profile" && s.target_profile_id) {
        if (s.target_user_id !== undefined) {
          usedCompositeKeys.add(`${s.target_user_id}:${s.target_profile_id}`);
        } else {
          usedProfileIds.add(s.target_profile_id);
        }
      }
    }
    return binProfiles.filter(
      (p) =>
        !usedCompositeKeys.has(p.key) &&
        !usedCompositeKeys.has(`${p.user_id}:${p.profile_id}`) &&
        !usedProfileIds.has(p.profile_id),
    );
  }, [binProfiles, scopedLayouts]);

  const profileOptionByTarget = useMemo(() => {
    const byComposite = new Map<string, BinMemberProfileOption>();
    const byId = new Map<string, BinMemberProfileOption>();
    for (const p of binProfiles) {
      byComposite.set(`${p.user_id}:${p.profile_id}`, p);
      byComposite.set(p.key, p);
      if (!byId.has(p.profile_id)) byId.set(p.profile_id, p);
    }
    return { byComposite, byId };
  }, [binProfiles]);

  const canAddAnyOverride =
    availableSubGroups.length > 0 || availableMembers.length > 0 || availableProfiles.length > 0;

  // Strictly filter out items already placed in the current rows list!
  const availableCollections = useMemo(
    () =>
      binCollections.filter(
        (c) => !rows.some((r) => r.kind === "bin_collection" && r.bin_collection_id === c.id),
      ),
    [binCollections, rows],
  );

  const availableSections = useMemo(
    () =>
      serverSections.filter(
        (s) =>
          !rows.some(
            (r) =>
              r.kind !== "bin_collection" &&
              (r.section_id === s.id ||
                r.id === s.id ||
                r.section_id === s.section_type ||
                r.id === s.section_type),
          ),
      ),
    [serverSections, rows],
  );

  useEffect(() => {
    if (pickCollectionId && !availableCollections.some((c) => c.id === pickCollectionId)) {
      setPickCollectionId("");
    }
  }, [pickCollectionId, availableCollections]);

  useEffect(() => {
    if (pickSectionId && !availableSections.some((s) => s.id === pickSectionId)) {
      setPickSectionId("");
    }
  }, [pickSectionId, availableSections]);

  function getScopeIcon(
    scopeKind: HomeScopeKind,
    targetUserId?: number,
    targetProfileId?: string,
  ) {
    if (scopeKind === "sub_group") return Users;
    if (scopeKind === "user") return User;
    const matched =
      (targetUserId !== undefined && targetProfileId
        ? profileOptionByTarget.byComposite.get(`${targetUserId}:${targetProfileId}`)
        : undefined) ??
      (targetProfileId ? profileOptionByTarget.byId.get(targetProfileId) : undefined);
    return matched && isProfileCappedOrChild(matched) ? Shield : UserCircle;
  }

  function openAddOverrideModal() {
    const defaultKind: HomeScopeKind =
      availableSubGroups.length > 0
        ? "sub_group"
        : availableMembers.length > 0
          ? "user"
          : "profile";
    setAddScopeKind(defaultKind);
    setAddTargetId(
      defaultKind === "sub_group"
        ? (availableSubGroups[0]?.id ?? "")
        : defaultKind === "user"
          ? (availableMembers[0]?.id ?? "")
          : (availableProfiles[0]?.key ?? ""),
    );
    setAddScopeDialogOpen(true);
  }

  function executeScopeSelection(selection: ActiveScopeSelection) {
    if (!layout) return;
    if (selection.kind === "default") {
      syncEditorForSelection(layout, selection);
      return;
    }
    if (selection.kind === "saved") {
      syncEditorForSelection(layout, selection);
      return;
    }
    // Draft selection
    setActiveScope(selection);
    setRows(sortAndReindexRows(layout.rows));
    setApplyMode("once");
    setProfileScope(selection.scope_kind === "profile" ? "primary" : (layout.profile_scope ?? "primary"));
    setAutoApply(layout.auto_apply);
    setDirty(true);
  }

  function requestSelectScope(selection: ActiveScopeSelection) {
    const isSame =
      selection.kind === activeScope.kind &&
      (selection.kind === "default" ||
        (selection.kind === "saved" &&
          activeScope.kind === "saved" &&
          selection.id === activeScope.id) ||
        (selection.kind === "draft" &&
          activeScope.kind === "draft" &&
          selection.scope_kind === activeScope.scope_kind &&
          selection.target_group_id === activeScope.target_group_id &&
          selection.target_user_id === activeScope.target_user_id &&
          selection.target_profile_id === activeScope.target_profile_id));
    if (isSame) return;

    if (dirty) {
      setPendingNavAction({ type: "select", selection });
      return;
    }
    executeScopeSelection(selection);
  }

  function requestOpenAddDialog() {
    if (dirty) {
      setPendingNavAction({ type: "open-add-dialog" });
      return;
    }
    openAddOverrideModal();
  }

  function handleConfirmDiscardAndProceed() {
    const action = pendingNavAction;
    setPendingNavAction(null);
    if (!action) return;
    if (action.type === "select") {
      executeScopeSelection(action.selection);
    } else if (action.type === "open-add-dialog") {
      if (layout) {
        syncEditorForSelection(layout, { kind: "default" });
      }
      openAddOverrideModal();
    }
  }

  function handleAddScopeKindChange(nextKind: HomeScopeKind) {
    setAddScopeKind(nextKind);
    setAddTargetId(
      nextKind === "sub_group"
        ? (availableSubGroups[0]?.id ?? "")
        : nextKind === "user"
          ? (availableMembers[0]?.id ?? "")
          : (availableProfiles[0]?.key ?? ""),
    );
  }

  function handleCreateDraftOverride(e: React.FormEvent) {
    e.preventDefault();
    if (!addTargetId) {
      toast.error(
        addScopeKind === "sub_group"
          ? `Choose a ${terms.subgroup_singular} to override.`
          : addScopeKind === "profile"
            ? "Choose a Profile to override."
            : "Choose a Member to override.",
      );
      return;
    }

    if (addScopeKind === "sub_group") {
      const sg = availableSubGroups.find((g) => g.id === addTargetId);
      if (!sg) return;
      const draft: ActiveScopeSelection = {
        kind: "draft",
        scope_kind: "sub_group",
        target_group_id: Number(sg.id),
        target_label: sg.name,
      };
      setAddScopeDialogOpen(false);
      executeScopeSelection(draft);
      toast.info(
        `Started customizing Home Screen override for ${terms.subgroup_singular} "${sg.name}".`,
      );
    } else if (addScopeKind === "profile") {
      const prof = availableProfiles.find((p) => p.key === addTargetId);
      if (!prof) return;
      const shortLabel = formatProfileShortLabel(prof);
      const draft: ActiveScopeSelection = {
        kind: "draft",
        scope_kind: "profile",
        target_user_id: prof.user_id,
        target_profile_id: prof.profile_id,
        target_label: shortLabel,
      };
      setAddScopeDialogOpen(false);
      executeScopeSelection(draft);
      toast.info(`Started customizing Home Screen override for Profile "${shortLabel}".`);
    } else {
      const member = availableMembers.find((m) => m.id === addTargetId);
      if (!member) return;
      const draft: ActiveScopeSelection = {
        kind: "draft",
        scope_kind: "user",
        target_user_id: Number(member.id),
        target_label: member.username,
      };
      setAddScopeDialogOpen(false);
      executeScopeSelection(draft);
      toast.info(`Started customizing Home Screen override for Member "${member.username}".`);
    }
  }

  function moveRow(index: number, delta: -1 | 1) {
    const target = index + delta;
    if (target < 0 || target >= rows.length) return;
    setRows((prev) => {
      const next = [...prev];
      const [item] = next.splice(index, 1);
      next.splice(target, 0, item);
      return next.map((r, i) => ({ ...r, position: i }));
    });
    setDirty(true);
  }

  function toggleRowVisible(index: number) {
    setRows((prev) => prev.map((r, i) => (i === index ? { ...r, visible: !r.visible } : r)));
    setDirty(true);
  }

  function removeRow(index: number) {
    setRows((prev) =>
      prev.filter((_, i) => i !== index).map((r, i) => ({ ...r, position: i })),
    );
    setDirty(true);
  }

  function handlePinCollection() {
    const col = availableCollections.find((c) => c.id === pickCollectionId);
    if (!col) return;
    setRows((prev) => {
      if (prev.some((r) => r.kind === "bin_collection" && r.bin_collection_id === col.id)) {
        return prev;
      }
      return [
        ...prev,
        {
          id: `bin-col-${col.id}`,
          title: col.title,
          kind: "bin_collection",
          bin_collection_id: col.id,
          visible: true,
          position: prev.length,
        },
      ];
    });
    setPickCollectionId("");
    setDirty(true);
  }

  function handleAddSection() {
    const sec = availableSections.find((s) => s.id === pickSectionId);
    if (!sec) return;
    setRows((prev) => {
      if (
        prev.some(
          (r) =>
            r.kind !== "bin_collection" &&
            (r.section_id === sec.id ||
              r.id === sec.id ||
              r.section_id === sec.section_type ||
              r.id === sec.section_type),
        )
      ) {
        return prev;
      }
      return [
        ...prev,
        {
          id: sec.id,
          title: sec.title || sec.default_title || sec.section_type,
          kind: "section",
          section_id: sec.id,
          visible: true,
          position: prev.length,
        },
      ];
    });
    setPickSectionId("");
    setDirty(true);
  }

  function handleResetRowsToDefault() {
    const base = sortAndReindexRows(layout?.rows);
    setRows(base);
    setDirty(true);
    toast.info("Loaded rows from Entire Bin (Default) layout.");
  }

  function buildScopedUpsertPayload(
    scope: Extract<ActiveScopeSelection, { kind: "saved" | "draft" }>,
  ): ScopedHomeLayoutUpsertInput {
    return {
      scope_kind: scope.scope_kind,
      ...(scope.scope_kind === "sub_group"
        ? { target_group_id: scope.target_group_id }
        : scope.scope_kind === "profile"
          ? {
              target_user_id: scope.target_user_id,
              target_profile_id: scope.target_profile_id,
            }
          : { target_user_id: scope.target_user_id }),
      ...(scope.scope_kind !== "profile" ? { profile_scope: profileScope } : {}),
      rows: rows.map((r, i) => ({ ...r, position: i })),
      apply_mode: applyMode,
      auto_apply_new_member: autoApply,
    };
  }

  async function saveActiveScopeToServer(): Promise<{
    scopeId?: string;
    updatedView?: HomeLayoutView;
  }> {
    if (activeScope.kind === "default") {
      await api.saveHomeLayout(bin.id, {
        rows: rows.map((r, i) => ({ ...r, position: i })),
        auto_apply: autoApply,
        apply_mode: applyMode,
        profile_scope: profileScope,
      });
      return {};
    }

    const payload = buildScopedUpsertPayload(activeScope);
    const updatedView = await api.upsertScopedHomeLayout(bin.id, payload);
    const matched =
      (activeScope.kind === "saved"
        ? (updatedView.scoped_layouts ?? []).find((s) => s.id === activeScope.id)
        : undefined) ??
      findMatchingScope(
        updatedView.scoped_layouts,
        activeScope.scope_kind,
        activeScope.target_group_id,
        activeScope.target_user_id,
        activeScope.target_profile_id,
      );
    return { scopeId: matched?.id, updatedView };
  }

  async function handleSave() {
    setSaving(true);
    try {
      const { scopeId, updatedView } = await saveActiveScopeToServer();
      if (activeScope.kind === "default") {
        toast.success("Saved Bin Default Home Screen layout.");
        setDirty(false);
        await Promise.all([loadLayout(false), onRefresh()]);
      } else {
        const label = formatScopeLabel(
          activeScope.scope_kind,
          activeScope.target_label,
          terms.subgroup_singular,
        );
        toast.success(`Saved Home Screen override for ${label}.`);
        if (updatedView) {
          const nextSel: ActiveScopeSelection = scopeId
            ? {
                kind: "saved",
                id: scopeId,
                scope_kind: activeScope.scope_kind,
                target_group_id: activeScope.target_group_id,
                target_user_id: activeScope.target_user_id,
                target_profile_id: activeScope.target_profile_id,
                target_label: activeScope.target_label,
              }
            : activeScope;
          applyLayoutView(updatedView, false, nextSel);
          await onRefresh();
        } else {
          setDirty(false);
          await Promise.all([loadLayout(false), onRefresh()]);
        }
      }
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save Home layout."));
    } finally {
      setSaving(false);
    }
  }

  async function handlePushActiveScope() {
    setPushing(true);
    try {
      if (activeScope.kind === "default") {
        if (dirty) {
          await api.saveHomeLayout(bin.id, {
            rows: rows.map((r, i) => ({ ...r, position: i })),
            auto_apply: autoApply,
            apply_mode: applyMode,
            profile_scope: profileScope,
          });
          setDirty(false);
        }
        const res = await api.pushHomeLayout(bin.id);
        if (res.failed > 0) {
          toast.warning(
            `Applied to ${res.applied} profile(s), ${res.failed} failed${res.errors?.[0] ? `: ${res.errors[0]}` : "."}`,
          );
        } else {
          toast.success(`Pushed Default Home Screen to ${res.applied} profile(s).`);
        }
        await Promise.all([loadLayout(false), onRefresh()]);
        return;
      }

      // Scoped override: save first if draft or dirty so we have a guaranteed saved scope ID
      let scopeId = activeScope.kind === "saved" ? activeScope.id : undefined;
      let resolvedSelection: ActiveScopeSelection = activeScope;
      if (dirty || activeScope.kind === "draft") {
        const saved = await saveActiveScopeToServer();
        scopeId = saved.scopeId ?? scopeId;
        if (scopeId) {
          resolvedSelection = {
            kind: "saved",
            id: scopeId,
            scope_kind: activeScope.scope_kind,
            target_group_id: activeScope.target_group_id,
            target_user_id: activeScope.target_user_id,
            target_profile_id: activeScope.target_profile_id,
            target_label: activeScope.target_label,
          };
          if (saved.updatedView) {
            applyLayoutView(saved.updatedView, false, resolvedSelection);
          }
        }
      }

      if (!scopeId) {
        throw new Error("Could not resolve saved override ID before pushing.");
      }

      const res = await api.pushScopedHomeLayout(bin.id, scopeId);
      const label = formatScopeLabel(
        activeScope.scope_kind,
        activeScope.target_label,
        terms.subgroup_singular,
      );
      if (res.failed > 0) {
        toast.warning(
          `Applied ${label} to ${res.applied} profile(s), ${res.failed} failed${res.errors?.[0] ? `: ${res.errors[0]}` : "."}`,
        );
      } else {
        toast.success(`Pushed ${label} Home Screen to ${res.applied} profile(s).`);
      }
      await Promise.all([loadLayout(false, resolvedSelection), onRefresh()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to push Home layout."));
    } finally {
      setPushing(false);
    }
  }

  async function handleConfirmRemoveOverride() {
    if (activeScope.kind === "default") {
      setRemoveOverrideOpen(false);
      return;
    }

    const label = formatScopeLabel(
      activeScope.scope_kind,
      activeScope.target_label,
      terms.subgroup_singular,
    );
    if (activeScope.kind === "draft") {
      setRemoveOverrideOpen(false);
      if (layout) {
        syncEditorForSelection(layout, { kind: "default" });
      }
      toast.info(`Discarded unsaved override for ${label}.`);
      return;
    }

    setRemovingOverride(true);
    try {
      const updated = await api.deleteScopedHomeLayout(bin.id, activeScope.id);
      setRemoveOverrideOpen(false);
      applyLayoutView(updated, false, { kind: "default" });
      toast.success(`Removed override for ${label}. Affected members now inherit the Bin Default.`);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to remove Home Screen override."));
    } finally {
      setRemovingOverride(false);
    }
  }

  async function handleToggleScheduleEnabled(sched: ScheduledHomeLayout, nextEnabled: boolean) {
    setBusyScheduleId(sched.id);
    try {
      await api.updateScheduledHomeLayout(bin.id, sched.id, {
        name: sched.name,
        start_date: sched.start_date,
        end_date: sched.end_date,
        timezone: sched.timezone || "UTC",
        enabled: nextEnabled,
        auto_push: sched.auto_push,
        rows: (sched.rows ?? []).map((r, i) => ({ ...r, position: i })),
      });
      toast.success(
        nextEnabled
          ? `Enabled scheduled layout "${sched.name}".`
          : `Disabled scheduled layout "${sched.name}".`,
      );
      await loadLayout(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update scheduled layout."));
    } finally {
      setBusyScheduleId(null);
    }
  }

  async function handleActivateSchedule(sched: ScheduledHomeLayout) {
    setBusyScheduleId(sched.id);
    try {
      const updated = await api.activateScheduledHomeLayout(bin.id, sched.id);
      const preserved = dirtyRef.current;
      applyLayoutView(updated, preserved);
      toast.success(
        preserved
          ? `Activated scheduled layout "${sched.name}". Your unsaved Home row edits were kept.`
          : `Activated scheduled layout "${sched.name}".`,
      );
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to activate scheduled layout."));
    } finally {
      setBusyScheduleId(null);
    }
  }

  async function handleRestoreDefault() {
    setRestoringDefault(true);
    try {
      const updated = await api.restoreDefaultHomeLayout(bin.id);
      const preserved = dirtyRef.current;
      applyLayoutView(updated, preserved);
      toast.success(
        preserved
          ? "Restored Bin Default Home Screen. Your unsaved row edits were kept."
          : "Restored Bin Default Home Screen.",
      );
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to restore Default Home Screen."));
    } finally {
      setRestoringDefault(false);
    }
  }

  async function handleConfirmDeleteSchedule() {
    if (!deletingSchedule) return;
    setDeleteBusy(true);
    try {
      await api.deleteScheduledHomeLayout(bin.id, deletingSchedule.id);
      toast.success(`Deleted scheduled layout "${deletingSchedule.name}".`);
      setDeletingSchedule(null);
      await Promise.all([loadLayout(true), onRefresh()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to delete scheduled layout."));
    } finally {
      setDeleteBusy(false);
    }
  }

  if (!enabled) {
    return (
      <div className="space-y-6">
        <PageHeader
          eyebrow={<Badge variant="secondary">{bin.name}</Badge>}
          title="Default Home Screen"
          subtitle={`Design a recommended Home row order and pin ${terms.collection_plural.toLowerCase()} for your members.`}
        />
        <EmptyPanel
          icon={LayoutTemplate}
          title={`Default Home Screen is disabled for this ${terms.group_singular}`}
          description={`Your server administrator has disabled Default Home Screen management for this ${terms.group_singular}.`}
        />
      </div>
    );
  }

  if (loading && !layout) {
    return <LoadingView label="Loading Default Home Screen..." />;
  }

  // Contextual metadata for the active scope card
  const isDefaultScope = activeScope.kind === "default";
  const isSingleProfileScope = activeScope.kind !== "default" && activeScope.scope_kind === "profile";
  const activeScopeTitle = isDefaultScope
    ? `Entire ${terms.group_singular} (Default)`
    : formatScopeLabel(activeScope.scope_kind, activeScope.target_label, terms.subgroup_singular);

  const activeTargetCount = isDefaultScope
    ? (layout?.total_members ?? 0)
    : savedActiveScope
      ? savedActiveScope.target_member_count
      : activeScope.scope_kind === "user" || activeScope.scope_kind === "profile"
        ? 1
        : members.filter((m) => Number(m.access_group_id) === activeScope.target_group_id).length;

  const activeAppliedCount = isDefaultScope
    ? (layout?.applied_count ?? 0)
    : (savedActiveScope?.applied_count ?? 0);

  const activeScopeDescription = isDefaultScope
    ? `Base Home screen layout inherited by all ${terms.group_singular} members who do not have a more specific ${terms.subgroup_singular}, Member, or Profile override.`
    : activeScope.scope_kind === "sub_group"
      ? `Custom Home screen override for members in the ${stripScopePrefix(activeScope.target_label, terms.subgroup_singular)} ${terms.subgroup_singular}. Overrides the Entire ${terms.group_singular} Default.`
      : activeScope.scope_kind === "profile"
        ? `Dedicated Home screen override for profile ${stripScopePrefix(activeScope.target_label, terms.subgroup_singular)}. Takes highest precedence over Member, ${terms.subgroup_singular}, and Entire ${terms.group_singular} layouts.`
        : `Personal Home screen override for ${stripScopePrefix(activeScope.target_label, terms.subgroup_singular)}. Takes precedence over both ${terms.subgroup_singular} and Entire ${terms.group_singular} layouts.`;

  const autoApplyDescription = isDefaultScope
    ? `Automatically push this Home layout when new accounts join the ${terms.group_singular}.`
    : activeScope.scope_kind === "sub_group"
      ? `Automatically push this layout when members join or move into this ${terms.subgroup_singular}.`
      : activeScope.scope_kind === "profile"
        ? "Automatically push this layout when this profile is initialized or synced."
        : "Automatically push this layout when this member's targeted profiles are initialized.";

  const pushButtonLabel = isDefaultScope
    ? "Push to All Members"
    : activeScope.scope_kind === "sub_group"
      ? "Push to Target Members"
      : activeScope.scope_kind === "profile"
        ? `Push to ${stripScopePrefix(activeScope.target_label, terms.subgroup_singular) || "Profile"}`
        : `Push to ${stripScopePrefix(activeScope.target_label, terms.subgroup_singular) || "Member"}`;

  const ActiveScopeIcon = isDefaultScope
    ? Globe
    : getScopeIcon(
        activeScope.scope_kind,
        activeScope.target_user_id,
        activeScope.target_profile_id,
      );

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{bin.name}</Badge>
            {layout && (
              <Badge variant="outline" className="tabular-nums">
                {layout.applied_count} / {layout.total_members} members applied
              </Badge>
            )}
            {scopedLayouts.length > 0 && (
              <Badge variant="info" className="tabular-nums">
                {scopedLayouts.length} scoped override{scopedLayouts.length === 1 ? "" : "s"}
              </Badge>
            )}
            {activeSchedule && (
              <Badge variant="warning">
                <Sparkles className="h-3 w-3" />
                Scheduled Active: {activeSchedule.name}
              </Badge>
            )}
          </div>
        }
        title="Default Home Screen"
        subtitle={`Order server sections, hide clutter, pin ${terms.collection_plural}, customize layouts per ${terms.subgroup_singular}, Member, or Profile, and schedule temporary layouts for date ranges.`}
        actions={
          <>
            {!readOnly && (isAdmin || bin.allow_shared_collections) && (
              <Button onClick={() => setShareShelfOpen(true)}>
                <Sparkles className="h-4 w-4" />
                Share a {terms.collection_singular}
              </Button>
            )}
            <Button
              variant="outline"
              onClick={() => void Promise.all([loadLayout(), loadBinProfiles()])}
              disabled={loading}
            >
              <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
              Refresh
            </Button>
          </>
        }
      />

      {error && <ErrorBanner message={error} onRetry={() => void loadLayout()} />}

      {/* Target Scope Switcher Bar */}
      <div className="border-border bg-surface/60 space-y-2.5 rounded-xl border p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-muted-foreground text-[0.6875rem] font-semibold tracking-wider uppercase">
            Target Scope
          </div>
          {scopedLayouts.length > 0 && (
            <span className="text-muted-foreground text-[0.7rem]">
              Priority: Profile override &rarr; Member override &rarr; {terms.subgroup_singular}{" "}
              override &rarr; Entire {terms.group_singular} (Default)
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2" role="tablist" aria-label="Home Screen Target Scopes">
          {/* Default Pill */}
          <button
            type="button"
            role="tab"
            aria-selected={isDefaultScope}
            onClick={() => requestSelectScope({ kind: "default" })}
            className={cn(
              "inline-flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors",
              isDefaultScope
                ? "border-primary/45 bg-primary/14 text-foreground shadow-xs"
                : "border-border bg-background/70 text-muted-foreground hover:bg-accent hover:text-foreground",
            )}
          >
            <Globe className="h-3.5 w-3.5 shrink-0" />
            <span>Entire {terms.group_singular} (Default)</span>
            {layout && (
              <span className="bg-secondary/80 text-muted-foreground rounded px-1.5 py-0.5 text-[0.65rem] tabular-nums">
                {layout.applied_count} / {layout.total_members}
              </span>
            )}
            {(isDefaultScope ? applyMode : layout?.apply_mode) === "always" && (
              <Badge variant="info" className="px-1.5 py-0 text-[0.625rem]">
                <Lock className="h-2.5 w-2.5" />
                Enforced
              </Badge>
            )}
          </button>

          {/* Existing Subgroup / Member / Profile Override Pills */}
          {scopedLayouts.map((scope) => {
            const isSelected = activeScope.kind === "saved" && activeScope.id === scope.id;
            const ScopeIcon = getScopeIcon(
              scope.scope_kind,
              scope.target_user_id,
              scope.target_profile_id,
            );
            const effectiveMode = isSelected ? applyMode : scope.apply_mode;
            const resolvedLabel = resolveScopeTargetLabel(
              scope,
              subGroups,
              members,
              binProfiles,
              terms.subgroup_singular,
            );

            return (
              <button
                key={scope.id}
                type="button"
                role="tab"
                aria-selected={isSelected}
                onClick={() =>
                  requestSelectScope({
                    kind: "saved",
                    id: scope.id,
                    scope_kind: scope.scope_kind,
                    target_group_id: scope.target_group_id,
                    target_user_id: scope.target_user_id,
                    target_profile_id: scope.target_profile_id,
                    target_label: resolvedLabel,
                  })
                }
                className={cn(
                  "inline-flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors",
                  isSelected
                    ? "border-primary/45 bg-primary/14 text-foreground shadow-xs"
                    : "border-border bg-background/70 text-muted-foreground hover:bg-accent hover:text-foreground",
                )}
              >
                <ScopeIcon className="h-3.5 w-3.5 shrink-0" />
                <span>
                  {formatScopeLabel(scope.scope_kind, resolvedLabel, terms.subgroup_singular)}
                </span>
                <span className="bg-secondary/80 text-muted-foreground rounded px-1.5 py-0.5 text-[0.65rem] tabular-nums">
                  {scope.applied_count} / {scope.target_member_count}
                </span>
                {effectiveMode === "always" && (
                  <Badge variant="info" className="px-1.5 py-0 text-[0.625rem]">
                    <Lock className="h-2.5 w-2.5" />
                    Enforced
                  </Badge>
                )}
              </button>
            );
          })}

          {/* Unsaved Draft Override Pill */}
          {activeScope.kind === "draft" && (() => {
            const DraftIcon = getScopeIcon(
              activeScope.scope_kind,
              activeScope.target_user_id,
              activeScope.target_profile_id,
            );
            return (
              <button
                type="button"
                role="tab"
                aria-selected={true}
                className="border-warning/60 bg-warning/10 text-foreground inline-flex cursor-default items-center gap-2 rounded-lg border px-3 py-1.5 text-xs font-medium shadow-xs"
              >
                <DraftIcon className="h-3.5 w-3.5 shrink-0" />
                <span>
                  {formatScopeLabel(
                    activeScope.scope_kind,
                    activeScope.target_label,
                    terms.subgroup_singular,
                  )}
                </span>
                <Badge variant="warning" className="px-1.5 py-0 text-[0.625rem]">
                  New
                </Badge>
              </button>
            );
          })()}

          {/* + Add Override Button */}
          {!readOnly && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={!canAddAnyOverride}
              title={
                canAddAnyOverride
                  ? `Create a custom Home Screen override for a ${terms.subgroup_singular}, specific Member, or specific Profile`
                  : `All ${terms.subgroup_plural}, Members, and Profiles already have custom overrides`
              }
              onClick={requestOpenAddDialog}
              className="h-8 border-dashed px-2.5 text-xs"
            >
              <Plus className="h-3.5 w-3.5" />
              Add Override
            </Button>
          )}
        </div>
      </div>

      {/* Active Scheduled Layout Banner */}
      {layout?.active_schedule_id && (
        <div className="border-warning/40 bg-warning/10 flex flex-col gap-3 rounded-xl border p-4 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-start gap-3">
            <div className="bg-warning/20 text-warning-label border-warning/30 flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border">
              <Sparkles className="h-4 w-4" />
            </div>
            <div className="space-y-0.5">
              <div className="text-warning-label text-sm font-semibold">
                Scheduled Layout Active:{" "}
                {activeSchedule
                  ? `${activeSchedule.name} (${formatDateWindow(activeSchedule.start_date, activeSchedule.end_date)})`
                  : layout.active_schedule_id}
              </div>
              <p className="text-muted-foreground text-xs">
                Members are currently receiving this scheduled Home screen layout. Restore your
                standard Default Home Screen early at any time.
              </p>
            </div>
          </div>
          {!readOnly && (
            <Button
              size="sm"
              variant="outline"
              className="border-warning/40 shrink-0"
              disabled={restoringDefault}
              onClick={() => void handleRestoreDefault()}
            >
              <RotateCcw className="h-3.5 w-3.5" />
              {restoringDefault ? "Restoring..." : "Restore Default Now"}
            </Button>
          )}
        </div>
      )}

      {/* Active Scope Configuration Card */}
      <Card className={cn("transition-colors", dirty && "border-warning")}>
        <CardHeader className="flex flex-col gap-4 lg:flex-row lg:items-start lg:justify-between">
          <div className="space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <ActiveScopeIcon className="text-primary h-4 w-4 shrink-0" />
              <CardTitle>{activeScopeTitle}</CardTitle>
              <Badge variant="outline" className="tabular-nums">
                {activeAppliedCount} / {activeTargetCount} applied
              </Badge>
              {!isSingleProfileScope && (
                <Badge variant="outline">{formatHomeProfileScopeShort(profileScope)}</Badge>
              )}
              {applyMode === "always" ? (
                <Badge variant="info">
                  <Lock className="h-3 w-3" />
                  Always Enforce on Sync
                </Badge>
              ) : (
                <Badge variant="secondary">Apply Once</Badge>
              )}
              {activeScope.kind === "draft" ? (
                <Badge variant="warning">Unsaved override</Badge>
              ) : dirty ? (
                <Badge variant="warning">Unsaved changes</Badge>
              ) : null}
            </div>
            <CardDescription>{activeScopeDescription}</CardDescription>
          </div>

          {!readOnly && (
            <div className="flex shrink-0 flex-wrap items-center gap-2">
              {!isDefaultScope && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  className="text-destructive hover:text-destructive"
                  disabled={saving || pushing || removingOverride}
                  onClick={() => setRemoveOverrideOpen(true)}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  Remove Override
                </Button>
              )}
              <Button
                type="button"
                size="sm"
                variant="secondary"
                disabled={saving || pushing}
                onClick={() => void handleSave()}
              >
                <Save className="h-3.5 w-3.5" />
                {saving ? "Saving..." : "Save Layout"}
              </Button>
              <Button
                type="button"
                size="sm"
                disabled={saving || pushing}
                onClick={() => void handlePushActiveScope()}
              >
                <Send className="h-3.5 w-3.5" />
                {pushing ? "Pushing..." : pushButtonLabel}
              </Button>
            </div>
          )}
        </CardHeader>

        <CardContent className="flex flex-col gap-5">
          {/* Apply Policy Selector */}
          <div className="flex flex-col gap-2">
            <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
              Apply Policy
            </Label>
            <div
              className="grid gap-3 sm:grid-cols-2"
              role="radiogroup"
              aria-label="Home Screen Apply Policy"
            >
              <button
                type="button"
                role="radio"
                aria-checked={applyMode === "once"}
                disabled={readOnly}
                onClick={() => {
                  if (applyMode !== "once") {
                    setApplyMode("once");
                    setDirty(true);
                  }
                }}
                className={cn(
                  "flex flex-col gap-1 rounded-xl border p-3.5 text-start transition-colors",
                  applyMode === "once"
                    ? "border-primary/50 bg-primary/10 text-foreground"
                    : "border-border bg-surface/40 text-muted-foreground hover:bg-accent/50 hover:text-foreground",
                  readOnly && "cursor-not-allowed opacity-60",
                )}
              >
                <div className="flex items-center gap-2 text-sm font-semibold">
                  <SlidersHorizontal
                    className={cn(
                      "h-4 w-4 shrink-0",
                      applyMode === "once" ? "text-primary" : "text-muted-foreground",
                    )}
                  />
                  <span>Apply Once (Respects User Edits)</span>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Pushes once; users can unpin or reorder their Home freely afterward without sync
                  forcing it back.
                </p>
              </button>

              <button
                type="button"
                role="radio"
                aria-checked={applyMode === "always"}
                disabled={readOnly}
                onClick={() => {
                  if (applyMode !== "always") {
                    setApplyMode("always");
                    setDirty(true);
                  }
                }}
                className={cn(
                  "flex flex-col gap-1 rounded-xl border p-3.5 text-start transition-colors",
                  applyMode === "always"
                    ? "border-info/50 bg-info/10 text-foreground"
                    : "border-border bg-surface/40 text-muted-foreground hover:bg-accent/50 hover:text-foreground",
                  readOnly && "cursor-not-allowed opacity-60",
                )}
              >
                <div className="flex items-center gap-2 text-sm font-semibold">
                  <Lock
                    className={cn(
                      "h-4 w-4 shrink-0",
                      applyMode === "always" ? "text-info-label" : "text-muted-foreground",
                    )}
                  />
                  <span>Always Enforce on Sync</span>
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Re-applies this layout during background syncs — ideal for shared displays, guest{" "}
                  {terms.subgroup_plural}, and managed screens.
                </p>
              </button>
            </div>
          </div>

          {/* Target Profiles & Auto-apply Row */}
          <div className={cn("grid gap-4", !isSingleProfileScope && "lg:grid-cols-2")}>
            {!isSingleProfileScope && (
              <div className="border-border/70 bg-surface/50 flex flex-col gap-1.5 rounded-xl border p-3.5">
                <Label
                  htmlFor="home-profile-scope"
                  className="text-muted-foreground text-xs font-semibold tracking-wide uppercase"
                >
                  Target Profiles
                </Label>
                <Select
                  value={profileScope}
                  disabled={readOnly}
                  onValueChange={(v) => {
                    const next = v as HomeProfileScope;
                    if (next !== profileScope) {
                      setProfileScope(next);
                      setDirty(true);
                    }
                  }}
                >
                  <SelectTrigger id="home-profile-scope">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="primary">Primary Profile Only</SelectItem>
                    <SelectItem value="all">All Profiles</SelectItem>
                    <SelectItem value="child">Restricted / Capped Profiles Only</SelectItem>
                    <SelectItem value="adult">Unrestricted Profiles Only</SelectItem>
                  </SelectContent>
                </Select>
                <p className="text-muted-foreground text-xs">
                  Choose which member profiles receive this layout during pushes and background
                  syncs.
                </p>
              </div>
            )}

            <div className="border-border/70 bg-surface/50 flex items-start gap-2.5 rounded-xl border p-3.5">
              <Switch
                id="home-auto-apply"
                checked={autoApply}
                disabled={readOnly}
                onCheckedChange={(checked) => {
                  setAutoApply(checked);
                  setDirty(true);
                }}
                className="mt-0.5 shrink-0"
              />
              <div className="space-y-0.5">
                <Label htmlFor="home-auto-apply" className="cursor-pointer text-sm font-semibold">
                  Auto-apply to new members
                </Label>
                <p className="text-muted-foreground text-xs">{autoApplyDescription}</p>
              </div>
            </div>
          </div>

          {/* Row Add Pickers */}
          <div className="grid gap-4 lg:grid-cols-2">
            {/* + Pin Curated Collection */}
            <div className="border-border/70 bg-surface/50 flex flex-col gap-1.5 rounded-xl border p-3.5">
              <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                Pin {terms.collection_singular}
              </Label>
              <div className="flex gap-2">
                <Select
                  value={pickCollectionId}
                  onValueChange={setPickCollectionId}
                  disabled={readOnly || availableCollections.length === 0}
                >
                  <SelectTrigger className="flex-1">
                    <SelectValue
                      placeholder={
                        binCollections.length === 0
                          ? `No ${terms.collection_plural.toLowerCase()} yet`
                          : availableCollections.length === 0
                            ? `All ${terms.collection_plural.toLowerCase()} placed`
                            : `Choose a ${terms.collection_singular.toLowerCase()}...`
                      }
                    />
                  </SelectTrigger>
                  <SelectContent>
                    {availableCollections.map((c) => (
                      <SelectItem key={c.id} value={c.id}>
                        {c.title}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Button
                  type="button"
                  variant="secondary"
                  disabled={readOnly || !pickCollectionId || availableCollections.length === 0}
                  onClick={handlePinCollection}
                >
                  <Plus className="h-4 w-4" />
                  Pin
                </Button>
              </div>
            </div>

            {/* + Add Server Section */}
            <div className="border-border/70 bg-surface/50 flex flex-col gap-1.5 rounded-xl border p-3.5">
              <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                Add Server Section
              </Label>
              <div className="flex gap-2">
                <Select
                  value={pickSectionId}
                  onValueChange={setPickSectionId}
                  disabled={readOnly || availableSections.length === 0}
                >
                  <SelectTrigger className="flex-1">
                    <SelectValue
                      placeholder={
                        serverSections.length === 0
                          ? "No server sections available"
                          : availableSections.length === 0
                            ? "All sections placed"
                            : "Choose a server section..."
                      }
                    />
                  </SelectTrigger>
                  <SelectContent>
                    {availableSections.map((s) => (
                      <SelectItem key={s.id} value={s.id}>
                        {s.title || s.default_title || s.section_type}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <Button
                  type="button"
                  variant="secondary"
                  disabled={readOnly || !pickSectionId || availableSections.length === 0}
                  onClick={handleAddSection}
                >
                  <Plus className="h-4 w-4" />
                  Add
                </Button>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

      {/* Interactive Home Row List */}
      <Card className={cn("transition-colors", dirty && "border-warning")}>
        <CardHeader className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle>Home Screen Rows</CardTitle>
            <CardDescription>
              {isSingleProfileScope
                ? `Rows appear in top-to-bottom order on the ${stripScopePrefix(activeScope.target_label, terms.subgroup_singular)} profile Home screen.`
                : `Rows appear in top-to-bottom order on each targeted profile's Home screen (${formatHomeProfileScopeLabel(profileScope)}).`}
            </CardDescription>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {!readOnly && !isDefaultScope && (layout?.rows?.length ?? 0) > 0 && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={handleResetRowsToDefault}
              >
                <Copy className="h-3.5 w-3.5" />
                Copy Bin Default Rows
              </Button>
            )}
            {dirty && <Badge variant="warning">Unsaved changes</Badge>}
          </div>
        </CardHeader>
        <CardContent>
          {rows.length === 0 ? (
            <EmptyPanel
              icon={LayoutTemplate}
              title="No Home rows configured"
              description={`Pin a ${terms.collection_singular} or add a Server Section above to start building this Home screen.`}
            />
          ) : (
            <div className="space-y-2">
              {rows.map((row, idx) => {
                const isCollection = row.kind === "bin_collection";
                return (
                  <div
                    key={`${row.kind}:${row.id}:${idx}`}
                    className={cn(
                      "flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 transition-colors",
                      row.visible
                        ? "border-border bg-surface/70"
                        : "border-border/60 bg-background/40 opacity-65",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      <span className="bg-secondary text-muted-foreground flex h-7 w-7 shrink-0 items-center justify-center rounded-lg text-xs font-semibold tabular-nums">
                        {idx + 1}
                      </span>
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate text-sm font-semibold">{row.title}</span>
                          <Badge variant={isCollection ? "info" : "secondary"}>
                            {isCollection ? (
                              <>
                                <FolderHeart className="h-3 w-3" />
                                {terms.collection_singular}
                              </>
                            ) : (
                              "Server Section"
                            )}
                          </Badge>
                          {!row.visible && <Badge variant="outline">Hidden</Badge>}
                        </div>
                      </div>
                    </div>

                    {!readOnly && (
                      <div className="flex items-center gap-1.5">
                        <Button
                          size="icon-sm"
                          variant="outline"
                          aria-label={`Move ${row.title} up`}
                          disabled={idx === 0}
                          onClick={() => moveRow(idx, -1)}
                        >
                          <ArrowUp className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          size="icon-sm"
                          variant="outline"
                          aria-label={`Move ${row.title} down`}
                          disabled={idx === rows.length - 1}
                          onClick={() => moveRow(idx, 1)}
                        >
                          <ArrowDown className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => toggleRowVisible(idx)}
                        >
                          {row.visible ? (
                            <>
                              <EyeOff className="h-3.5 w-3.5" />
                              Hide
                            </>
                          ) : (
                            <>
                              <Eye className="h-3.5 w-3.5" />
                              Show
                            </>
                          )}
                        </Button>
                        <Button
                          size="icon-sm"
                          variant="outline"
                          aria-label={`Remove ${row.title}`}
                          className="text-destructive hover:text-destructive"
                          onClick={() => removeRow(idx)}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Scheduled Home Screens Card */}
      <Card>
        <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <CardTitle className="flex items-center gap-2">
              <CalendarRange className="text-primary h-4 w-4" />
              Scheduled Home Screens
              {schedules.length > 0 && (
                <Badge variant="outline" className="tabular-nums">
                  {schedules.length}
                </Badge>
              )}
            </CardTitle>
            <CardDescription>
              Schedule Home screen layouts that swap in automatically on start dates and revert
              cleanly to your Default Home Screen afterward.
            </CardDescription>
          </div>
          {!readOnly && (
            <Button
              size="sm"
              onClick={() => {
                setEditingSchedule(null);
                setScheduleDialogOpen(true);
              }}
            >
              <Plus className="h-4 w-4" />
              New Scheduled Layout
            </Button>
          )}
        </CardHeader>
        <CardContent>
          {schedules.length === 0 ? (
            <EmptyPanel
              icon={CalendarRange}
              title="No Home screens scheduled"
              description={`Create a scheduled layout to temporarily pin ${terms.collection_plural.toLowerCase()} or reorder sections for a date window, then automatically revert when it ends.`}
              action={
                !readOnly ? (
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() => {
                      setEditingSchedule(null);
                      setScheduleDialogOpen(true);
                    }}
                  >
                    <Plus className="h-4 w-4" />
                    New Scheduled Layout
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <div className="space-y-3">
              {schedules.map((sched) => {
                const isActive = layout?.active_schedule_id === sched.id;
                const isBusy = busyScheduleId === sched.id;
                const rowCount = (sched.rows ?? []).length;

                return (
                  <div
                    key={sched.id}
                    className={cn(
                      "flex flex-col gap-3 rounded-xl border p-4 transition-colors sm:flex-row sm:items-center sm:justify-between",
                      isActive
                        ? "border-warning/45 bg-warning/8"
                        : sched.enabled
                          ? "border-border bg-surface/60"
                          : "border-border/60 bg-background/40 opacity-75",
                    )}
                  >
                    <div className="flex min-w-0 items-start gap-3">
                      <Switch
                        id={`sched-en-${sched.id}`}
                        checked={sched.enabled}
                        disabled={readOnly || isBusy}
                        onCheckedChange={(checked) =>
                          void handleToggleScheduleEnabled(sched, checked)
                        }
                        className="mt-0.5 shrink-0"
                        aria-label={`Enable ${sched.name}`}
                      />
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <Label
                            htmlFor={`sched-en-${sched.id}`}
                            className="cursor-pointer text-sm font-semibold"
                          >
                            {sched.name}
                          </Label>
                          {isActive ? (
                            <Badge variant="warning">
                              <Sparkles className="h-3 w-3" />
                              Active Now
                            </Badge>
                          ) : sched.enabled ? (
                            <Badge variant="info">Scheduled</Badge>
                          ) : (
                            <Badge variant="secondary">Disabled</Badge>
                          )}
                          {sched.auto_push && (
                            <Badge variant="outline" className="text-[0.65rem]">
                              Auto-push
                            </Badge>
                          )}
                        </div>
                        <div className="text-muted-foreground flex flex-wrap items-center gap-2 text-xs tabular-nums">
                          <span className="text-foreground/90 font-medium">
                            {formatDateWindow(sched.start_date, sched.end_date)}
                          </span>
                          <span>·</span>
                          <span>{sched.timezone || "UTC"}</span>
                          <span>·</span>
                          <span>
                            {rowCount} row{rowCount === 1 ? "" : "s"}
                          </span>
                        </div>
                      </div>
                    </div>

                    {!readOnly && (
                      <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                        {!isActive && (
                          <Button
                            size="sm"
                            variant="secondary"
                            disabled={isBusy}
                            onClick={() => void handleActivateSchedule(sched)}
                          >
                            <Play className="h-3.5 w-3.5" />
                            Activate Now
                          </Button>
                        )}
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={isBusy}
                          onClick={() => {
                            setEditingSchedule(sched);
                            setScheduleDialogOpen(true);
                          }}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                          Edit
                        </Button>
                        <Button
                          size="icon-sm"
                          variant="outline"
                          disabled={isBusy}
                          aria-label={`Delete ${sched.name}`}
                          className="text-destructive hover:text-destructive"
                          onClick={() => setDeletingSchedule(sched)}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Add Scoped Override Dialog */}
      <Dialog open={addScopeDialogOpen} onOpenChange={setAddScopeDialogOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <LayoutTemplate className="text-primary h-5 w-5 shrink-0" />
              Add Home Screen Override
            </DialogTitle>
            <DialogDescription>
              Pick a {terms.subgroup_singular}, Specific Member, or Specific Profile to customize.
              The new override starts pre-filled from your Entire {terms.group_singular} (Default)
              rows so it&apos;s quick to tailor.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={handleCreateDraftOverride} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label>Override Target Type</Label>
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                <button
                  type="button"
                  disabled={availableSubGroups.length === 0}
                  onClick={() => handleAddScopeKindChange("sub_group")}
                  className={cn(
                    "flex items-center justify-center gap-2 rounded-lg border px-3 py-2 text-xs font-medium transition-colors",
                    addScopeKind === "sub_group"
                      ? "border-primary/50 bg-primary/12 text-foreground"
                      : "border-border bg-surface/50 text-muted-foreground hover:text-foreground",
                    availableSubGroups.length === 0 && "cursor-not-allowed opacity-50",
                  )}
                >
                  <Users className="h-3.5 w-3.5 shrink-0" />
                  <span>
                    {terms.subgroup_singular} ({availableSubGroups.length})
                  </span>
                </button>
                <button
                  type="button"
                  disabled={availableMembers.length === 0}
                  onClick={() => handleAddScopeKindChange("user")}
                  className={cn(
                    "flex items-center justify-center gap-2 rounded-lg border px-3 py-2 text-xs font-medium transition-colors",
                    addScopeKind === "user"
                      ? "border-primary/50 bg-primary/12 text-foreground"
                      : "border-border bg-surface/50 text-muted-foreground hover:text-foreground",
                    availableMembers.length === 0 && "cursor-not-allowed opacity-50",
                  )}
                >
                  <User className="h-3.5 w-3.5 shrink-0" />
                  <span>Specific Member ({availableMembers.length})</span>
                </button>
                <button
                  type="button"
                  disabled={availableProfiles.length === 0}
                  onClick={() => handleAddScopeKindChange("profile")}
                  className={cn(
                    "flex items-center justify-center gap-2 rounded-lg border px-3 py-2 text-xs font-medium transition-colors",
                    addScopeKind === "profile"
                      ? "border-primary/50 bg-primary/12 text-foreground"
                      : "border-border bg-surface/50 text-muted-foreground hover:text-foreground",
                    availableProfiles.length === 0 && "cursor-not-allowed opacity-50",
                  )}
                >
                  <UserCircle className="h-3.5 w-3.5 shrink-0" />
                  <span>Specific Profile ({availableProfiles.length})</span>
                </button>
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="add-scope-target">
                {addScopeKind === "sub_group"
                  ? terms.subgroup_singular
                  : addScopeKind === "profile"
                    ? "Member Profile"
                    : "Member"}
              </Label>
              <Select
                value={addTargetId}
                onValueChange={setAddTargetId}
                disabled={addScopeKind === "profile" && profilesLoading}
              >
                <SelectTrigger id="add-scope-target">
                  <SelectValue
                    placeholder={
                      addScopeKind === "sub_group"
                        ? `Choose a ${terms.subgroup_singular}...`
                        : addScopeKind === "profile"
                          ? profilesLoading
                            ? "Loading member profiles..."
                            : "Choose a Member Profile..."
                          : `Choose a ${terms.group_singular} Member...`
                    }
                  />
                </SelectTrigger>
                <SelectContent>
                  {addScopeKind === "sub_group"
                    ? availableSubGroups.map((sg) => {
                        const count = members.filter(
                          (m) => Number(m.access_group_id) === Number(sg.id),
                        ).length;
                        return (
                          <SelectItem key={sg.id} value={sg.id}>
                            {sg.name} ({count} member{count === 1 ? "" : "s"})
                          </SelectItem>
                        );
                      })
                    : addScopeKind === "profile"
                      ? availableProfiles.map((prof) => (
                          <SelectItem key={prof.key} value={prof.key}>
                            {formatProfileOptionLabel(prof)}
                          </SelectItem>
                        ))
                      : availableMembers.map((m) => (
                          <SelectItem key={m.id} value={m.id}>
                            {m.username}
                            {m.sub_group_name ? ` · ${m.sub_group_name}` : ""}
                          </SelectItem>
                        ))}
                </SelectContent>
              </Select>
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setAddScopeDialogOpen(false)}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={!addTargetId}>
                <Plus className="h-4 w-4" />
                Customize Layout
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <SeasonalLayoutDialog
        open={scheduleDialogOpen}
        onOpenChange={setScheduleDialogOpen}
        binId={bin.id}
        editing={editingSchedule}
        defaultRows={baseDefaultRows}
        binCollections={binCollections}
        serverSections={serverSections}
        onSaved={async () => {
          await Promise.all([loadLayout(true), onRefresh()]);
        }}
      />

      <ConfirmActionDialog
        open={deletingSchedule !== null}
        onOpenChange={(open) => !open && setDeletingSchedule(null)}
        title={`Delete scheduled layout "${deletingSchedule?.name ?? ""}"?`}
        description="This permanently removes this scheduled Home screen layout. If it is currently active, your Bin will revert to its standard Default Home Screen."
        confirmLabel="Delete Schedule"
        busy={deleteBusy}
        onConfirm={handleConfirmDeleteSchedule}
      />

      <ConfirmActionDialog
        open={removeOverrideOpen}
        onOpenChange={(open) => !open && setRemoveOverrideOpen(false)}
        title={`Remove override for ${activeScopeTitle}?`}
        description={
          activeScope.kind === "draft"
            ? `Discard this unsaved override and return to the Entire ${terms.group_singular} (Default) Home Screen?`
            : activeScope.kind === "saved" && activeScope.scope_kind === "sub_group"
              ? `This removes the custom Home screen override for this ${terms.subgroup_singular}. Affected members will revert to inheriting the ${terms.group_singular} Default Home Screen (unless they have a Member or Profile override).`
              : activeScope.kind === "saved" && activeScope.scope_kind === "profile"
                ? `This removes the dedicated Home screen override for this profile. It will revert to inheriting its Member override, ${terms.subgroup_singular} override, or the ${terms.group_singular} Default Home Screen.`
                : `This removes the personal Home screen override for this member. They will revert to inheriting their ${terms.subgroup_singular} override or the ${terms.group_singular} Default Home Screen.`
        }
        confirmLabel="Remove Override"
        busy={removingOverride}
        onConfirm={handleConfirmRemoveOverride}
      />

      <ConfirmActionDialog
        open={pendingNavAction !== null}
        onOpenChange={(open) => !open && setPendingNavAction(null)}
        title="Discard unsaved Home Screen changes?"
        description={`You have unsaved changes on ${activeScopeTitle}. Switching scopes now will discard those edits.`}
        confirmLabel="Discard Changes"
        onConfirm={handleConfirmDiscardAndProceed}
      />

      <ShareShelfDialog
        open={shareShelfOpen}
        onOpenChange={setShareShelfOpen}
        overview={overview}
        isAdmin={isAdmin}
        onCompleted={async () => {
          await Promise.all([loadLayout(true), onRefresh()]);
        }}
      />
    </div>
  );
}
