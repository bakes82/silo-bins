import {
  AlertTriangle,
  ArrowRight,
  ChevronDown,
  ChevronUp,
  ExternalLink,
  FolderHeart,
  LayoutTemplate,
  Loader2,
  RefreshCw,
  Shield,
  Sparkles,
  Trash2,
  UserCircle,
  Users,
  X,
} from "lucide-react";
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { PageHeader } from "@/components/page/PageHeader";
import { EmptyPanel, ErrorBanner } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatRelativeTime } from "@/lib/format";
import { formatProfileOptionLabel, isProfileCappedOrChild } from "@/lib/profiles";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import { ShareShelfDialog } from "@/surfaces/bin/ShareShelfDialog";
import type {
  CollectionTargetProfileMode,
  MirrorState,
  BinMemberProfileOption,
  BinOverview,
  SourceCollectionItem,
} from "@/types";

interface BinCollectionsTabProps {
  overview: BinOverview;
  isAdmin: boolean;
  onRefresh: () => Promise<void> | void;
  onOpenHomeLayout?: () => void;
}

function collectionTypeBadge(type: string) {
  const lower = (type || "manual").toLowerCase();
  if (lower === "smart") return { label: "Smart", variant: "info" as const };
  if (lower === "mdblist") return { label: "MDBList", variant: "warning" as const };
  if (lower === "tmdb") return { label: "TMDB", variant: "success" as const };
  return { label: "Manual", variant: "secondary" as const };
}

function MirrorStatusTable({
  mirrors,
  totalItems,
}: {
  mirrors: Record<string, MirrorState> | null | undefined;
  totalItems: number;
}) {
  const rows = useMemo(() => {
    return Object.values(mirrors ?? {}).sort((a, b) => {
      const userCmp = (a.username || "").localeCompare(b.username || "");
      if (userCmp !== 0) return userCmp;
      return (a.profile_name || "").localeCompare(b.profile_name || "");
    });
  }, [mirrors]);

  const userMirrorCounts = useMemo(() => {
    const counts = new Map<number, number>();
    for (const r of rows) {
      counts.set(r.user_id, (counts.get(r.user_id) ?? 0) + 1);
    }
    return counts;
  }, [rows]);

  const [expandedRowKeys, setExpandedRowKeys] = useState<Set<string>>(() => new Set());

  function toggleRow(key: string) {
    setExpandedRowKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  if (rows.length === 0) {
    return (
      <p className="text-muted-foreground py-3 text-xs">
        No member mirrors recorded yet. Click <strong>Sync Now</strong> to mirror titles to Bin
        members.
      </p>
    );
  }

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Member</TableHead>
          <TableHead>Profile</TableHead>
          <TableHead>Synced</TableHead>
          <TableHead>Filtered</TableHead>
          <TableHead>Last Synced</TableHead>
          <TableHead>Status</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((m) => {
          const rowKey = `${m.user_id}:${m.profile_id}`;
          const skippedItems = m.skipped_items ?? [];
          const skippedCount = Math.max(m.filtered_items, skippedItems.length);
          const hasSkipped = skippedCount > 0;
          const isExpanded = hasSkipped && expandedRowKeys.has(rowKey);
          const username = m.username?.trim() || `User #${m.user_id}`;
          const profileName = m.profile_name?.trim() || "";
          const hasMultipleProfiles = (userMirrorCounts.get(m.user_id) ?? 0) > 1;
          const profileDiffers =
            Boolean(profileName) && profileName.toLowerCase() !== username.toLowerCase();
          const showCombined = Boolean(profileName) && (profileDiffers || hasMultipleProfiles);

          return (
            <Fragment key={rowKey}>
              <TableRow>
                <TableCell className="font-medium">
                  {showCombined ? (
                    <span>
                      {username}{" "}
                      <span className="text-muted-foreground font-normal">/</span>{" "}
                      <span>{profileName}</span>
                    </span>
                  ) : (
                    username
                  )}
                </TableCell>
                <TableCell className="text-muted-foreground text-xs">
                  {profileName || "Primary"}
                </TableCell>
                <TableCell className="text-xs font-medium tabular-nums">
                  {m.synced_items} / {totalItems}
                </TableCell>
                <TableCell className="text-xs tabular-nums">
                  {hasSkipped ? (
                    <button
                      type="button"
                      onClick={() => toggleRow(rowKey)}
                      aria-expanded={isExpanded}
                      className="bg-warning/12 text-warning-label border-warning/25 hover:bg-warning/20 focus-visible:ring-ring/50 inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-0.5 text-xs font-medium whitespace-nowrap transition-colors focus-visible:ring-[3px] focus-visible:outline-none"
                    >
                      <span>{skippedCount} skipped</span>
                      {isExpanded ? (
                        <ChevronUp className="h-3 w-3 shrink-0" />
                      ) : (
                        <ChevronDown className="h-3 w-3 shrink-0" />
                      )}
                    </button>
                  ) : (
                    <span className="text-muted-foreground">0</span>
                  )}
                </TableCell>
                <TableCell className="text-muted-foreground text-xs tabular-nums">
                  {formatRelativeTime(m.last_synced_at)}
                </TableCell>
                <TableCell>
                  {m.last_error ? (
                    <div className="space-y-0.5">
                      <Badge variant="dangerSoft" title={m.last_error}>
                        Error
                      </Badge>
                      <p className="text-destructive max-w-[240px] truncate text-[0.6875rem]" title={m.last_error}>
                        {m.last_error}
                      </p>
                    </div>
                  ) : (
                    <Badge variant="success">Synced</Badge>
                  )}
                </TableCell>
              </TableRow>

              {isExpanded && (
                <TableRow className="hover:bg-transparent">
                  <TableCell colSpan={6} className="bg-warning/5 px-3 py-2.5 whitespace-normal">
                    <div className="border-warning/25 bg-background/75 rounded-lg border px-3 py-2.5">
                      <div className="text-warning-label mb-1.5 flex items-center gap-1.5 text-[0.6875rem] font-semibold tracking-wider uppercase">
                        <AlertTriangle className="h-3 w-3 shrink-0" />
                        Skipped Titles ({skippedCount})
                      </div>
                      {skippedItems.length > 0 ? (
                        <ul className="space-y-1.5 text-xs">
                          {skippedItems.map((si, idx) => (
                            <li
                              key={`${si.item_id || si.title}-${idx}`}
                              className="border-border/50 flex flex-wrap items-baseline gap-x-1.5 gap-y-0.5 border-b pb-1.5 last:border-b-0 last:pb-0"
                            >
                              <span className="text-foreground font-medium">
                                {si.title || si.item_id || "Untitled"}
                              </span>
                              <span className="text-muted-foreground">—</span>
                              <span className="text-muted-foreground">
                                {si.reason ||
                                  "Filtered by profile maturity cap or library access"}
                              </span>
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <p className="text-muted-foreground text-xs">
                          Click <strong>Sync Now</strong> to load exact skipped title details.
                        </p>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              )}
            </Fragment>
          );
        })}
      </TableBody>
    </Table>
  );
}

export function BinCollectionsTab({
  overview,
  isAdmin,
  onRefresh,
  onOpenHomeLayout,
}: BinCollectionsTabProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canHomeSections = hasCap("home_sections");
  const { bin } = overview;
  const subGroups = overview.sub_groups ?? [];
  const isHelper = overview.viewer_role === "helper";
  const readOnly = overview.read_only_profile || isHelper;
  const enabled = isAdmin || bin.allow_shared_collections;

  const [sourceCollections, setSourceCollections] = useState<SourceCollectionItem[]>([]);
  const [sourceLoading, setSourceLoading] = useState(true);
  const [sourceError, setSourceError] = useState<string | null>(null);
  const [binProfiles, setBinProfiles] = useState<BinMemberProfileOption[]>([]);
  const [profilesLoading, setProfilesLoading] = useState(false);
  const [busySourceKeys, setBusySourceKeys] = useState<Set<string>>(() => new Set());
  const [expandedSourceKeys, setExpandedSourceKeys] = useState<Set<string>>(new Set());
  const [dismissedLegacy, setDismissedLegacy] = useState(false);
  const [deletingLegacyId, setDeletingLegacyId] = useState<string | null>(null);

  // Specific Profiles picker dialog state (non-auto-closing)
  const [profilePickerItem, setProfilePickerItem] = useState<SourceCollectionItem | null>(null);
  const [draftProfileKeys, setDraftProfileKeys] = useState<string[]>([]);
  const [savingProfilePicker, setSavingProfilePicker] = useState(false);
  const [shareShelfOpen, setShareShelfOpen] = useState(false);

  const requestIdRef = useRef(0);
  const profilesRequestIdRef = useRef(0);

  const legacyCollections = useMemo(
    () => (overview.collections ?? []).filter((c) => !c.source_collection_id),
    [overview.collections],
  );

  const loadSourceCollections = useCallback(async () => {
    const reqId = ++requestIdRef.current;
    setSourceLoading(true);
    setSourceError(null);
    try {
      const items = await api.listSourceCollections(bin.id);
      if (reqId !== requestIdRef.current) return;
      setSourceCollections(items);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      setSourceError(
        getErrorMessage(err, `Failed to load ${terms.collection_plural.toLowerCase()}.`),
      );
    } finally {
      if (reqId === requestIdRef.current) {
        setSourceLoading(false);
      }
    }
  }, [bin.id, terms.collection_plural]);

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
    setSourceCollections([]);
    setSourceError(null);
    setBinProfiles([]);
    setProfilePickerItem(null);
    setDraftProfileKeys([]);
    if (enabled) {
      void loadSourceCollections();
      void loadBinProfiles();
    } else {
      setSourceLoading(false);
      setProfilesLoading(false);
    }
    return () => {
      requestIdRef.current += 1;
      profilesRequestIdRef.current += 1;
    };
  }, [enabled, bin.id, loadSourceCollections, loadBinProfiles]);

  const groupedProfiles = useMemo(() => {
    const groups = new Map<
      number,
      {
        userId: number;
        username: string;
        groupName: string;
        profiles: BinMemberProfileOption[];
      }
    >();
    for (const p of binProfiles) {
      let g = groups.get(p.user_id);
      if (!g) {
        g = {
          userId: p.user_id,
          username: p.username || `User #${p.user_id}`,
          groupName: p.group_name || "",
          profiles: [],
        };
        groups.set(p.user_id, g);
      }
      g.profiles.push(p);
    }
    return Array.from(groups.values())
      .map((g) => ({
        ...g,
        profiles: [...g.profiles].sort((a, b) => {
          if (a.is_primary !== b.is_primary) return a.is_primary ? -1 : 1;
          return a.profile_name.localeCompare(b.profile_name);
        }),
      }))
      .sort((a, b) => a.username.localeCompare(b.username));
  }, [binProfiles]);

  function openProfilePicker(item: SourceCollectionItem) {
    setProfilePickerItem(item);
    setDraftProfileKeys(Array.from(new Set(item.target_profile_keys ?? [])));
  }

  function toggleDraftProfileKey(key: string) {
    setDraftProfileKeys((prev) =>
      prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key],
    );
  }

  async function handleSaveSpecificProfiles() {
    if (!profilePickerItem) return;
    if (draftProfileKeys.length === 0) {
      toast.error(
        "Select at least one profile, or switch Profiles mode to Primary, All, or Restricted.",
      );
      return;
    }
    setSavingProfilePicker(true);
    try {
      const ok = await handleShareUpdate(profilePickerItem, {
        target_profile_mode: "specific",
        target_profile_keys: draftProfileKeys,
      });
      if (ok) {
        setProfilePickerItem(null);
      }
    } finally {
      setSavingProfilePicker(false);
    }
  }

  const uniqueSourceOwners = useMemo(() => {
    const names = new Set(sourceCollections.map((s) => s.source_username).filter(Boolean));
    return names.size;
  }, [sourceCollections]);

  function sourceKey(item: SourceCollectionItem) {
    return `${item.source_user_id}:${item.source_profile_id}:${item.source_collection_id}`;
  }

  function toggleExpandedSource(key: string) {
    setExpandedSourceKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  function markBusySource(key: string) {
    setBusySourceKeys((prev) => {
      const next = new Set(prev);
      next.add(key);
      return next;
    });
  }

  function clearBusySource(key: string) {
    setBusySourceKeys((prev) => {
      if (!prev.has(key)) return prev;
      const next = new Set(prev);
      next.delete(key);
      return next;
    });
  }

  async function handleShareUpdate(
    item: SourceCollectionItem,
    patch: {
      enabled?: boolean;
      target_sub_group_ids?: number[];
      target_profile_mode?: CollectionTargetProfileMode;
      target_profile_keys?: string[];
      cleanup_mirrors?: boolean;
    },
  ): Promise<boolean> {
    const key = sourceKey(item);
    markBusySource(key);
    try {
      const nextEnabled = patch.enabled ?? item.shared;
      const nextTargets = patch.target_sub_group_ids ?? item.target_sub_group_ids ?? [];
      const nextProfileMode: CollectionTargetProfileMode =
        patch.target_profile_mode ?? item.target_profile_mode ?? "primary";
      const nextProfileKeys =
        patch.target_profile_keys ??
        (nextProfileMode === "specific" ? (item.target_profile_keys ?? []) : []);
      const updated = await api.shareSourceCollection(bin.id, {
        source_user_id: item.source_user_id,
        source_profile_id: item.source_profile_id,
        source_collection_id: item.source_collection_id,
        enabled: nextEnabled,
        target_sub_group_ids: nextTargets,
        target_profile_mode: nextProfileMode,
        target_profile_keys: nextProfileMode === "specific" ? nextProfileKeys : [],
        cleanup_mirrors: patch.cleanup_mirrors ?? !nextEnabled,
      });
      if (updated.cleanup_result?.partial_cleanup_failure) {
        toast.warning(
          `Stopped sharing "${item.name}", but ${updated.cleanup_result.pending_cleanup_count} mirror cleanup(s) failed and were queued for automatic retry.`,
        );
      } else if (updated.last_sync_summary?.partial_failure) {
        toast.warning(
          `Updated "${item.name}" with ${updated.last_sync_summary.failed_mirrors} mirror sync error(s): ${updated.last_sync_summary.last_error || "Check mirror details."}`,
        );
      } else {
        toast.success(
          patch.enabled !== undefined
            ? nextEnabled
              ? `Shared "${item.name}" with ${bin.name}.`
              : `Stopped sharing "${item.name}" with ${bin.name}.`
            : `Updated sharing settings for "${item.name}".`,
        );
      }
      await Promise.all([loadSourceCollections(), onRefresh()]);
      return true;
    } catch (err) {
      toast.error(
        getErrorMessage(err, `Failed to update ${terms.collection_singular.toLowerCase()} sharing.`),
      );
      return false;
    } finally {
      clearBusySource(key);
    }
  }

  async function handleSyncBinCollection(colId: string, label: string, key?: string) {
    if (key) markBusySource(key);
    try {
      const synced = await api.syncCollection(bin.id, colId);
      const failedCount = synced.last_sync_summary?.failed_mirrors ?? 0;
      if (synced.last_sync_summary?.partial_failure || failedCount > 0) {
        toast.warning(
          `Synced "${label}" with ${failedCount} mirror error(s): ${synced.last_sync_summary?.last_error || "Inspect mirror status below."}`,
        );
      } else {
        toast.success(`Synced "${label}" across ${terms.group_singular} members.`);
      }
      await Promise.all([loadSourceCollections(), onRefresh()]);
    } catch (err) {
      toast.error(
        getErrorMessage(err, `Failed to sync ${terms.collection_singular.toLowerCase()}.`),
      );
    } finally {
      if (key) clearBusySource(key);
    }
  }

  async function handleDeleteLegacyCollection(colId: string, title: string) {
    setDeletingLegacyId(colId);
    try {
      const res = await api.deleteCollection(bin.id, colId, true);
      if (res?.partial_cleanup_failure) {
        toast.warning(
          `Removed "${title}", but ${res.pending_cleanup_count} member mirror(s) could not be deleted yet and were queued for automatic retry.`,
        );
      } else {
        toast.success(
          `Removed legacy ${terms.collection_singular.toLowerCase()} "${title}" and cleaned up member mirrors.`,
        );
      }
      await onRefresh();
    } catch (err) {
      toast.error(
        getErrorMessage(err, `Failed to remove legacy ${terms.collection_singular.toLowerCase()}.`),
      );
    } finally {
      setDeletingLegacyId(null);
    }
  }

  if (!enabled) {
    return (
      <div className="space-y-6">
        <PageHeader
          eyebrow={<Badge variant="secondary">{bin.name}</Badge>}
          title={terms.collection_plural}
          subtitle={`Share your ${terms.collection_plural.toLowerCase()} across ${terms.group_singular} members, mirrored safely within each member's library and content-rating permissions.`}
        />
        <EmptyPanel
          icon={FolderHeart}
          title={`${terms.collection_plural} are disabled for this ${terms.group_singular}`}
          description={`Your server administrator has disabled ${terms.collection_plural} in Owner Setup for this ${terms.group_singular}.`}
        />
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={<Badge variant="secondary">{bin.name}</Badge>}
        title={terms.collection_plural}
        subtitle={`Curate ${terms.collection_plural.toLowerCase()} in Silo, then toggle them on here to mirror and keep them synced across your ${terms.group_singular} or selected ${terms.subgroup_plural}.`}
        actions={
          <>
            {!readOnly && (
              <Button onClick={() => setShareShelfOpen(true)}>
                <Sparkles className="h-4 w-4" />
                Share a {terms.collection_singular}
              </Button>
            )}
            {!readOnly && (
              <Button variant="outline" asChild>
                <a href="/collections">
                  Manage in Silo
                  <ExternalLink className="h-3.5 w-3.5" />
                </a>
              </Button>
            )}
            <Button
              variant="outline"
              onClick={() =>
                void Promise.all([loadSourceCollections(), loadBinProfiles(), onRefresh()])
              }
              disabled={sourceLoading}
            >
              <RefreshCw className={`h-4 w-4 ${sourceLoading ? "animate-spin" : ""}`} />
              Refresh
            </Button>
          </>
        }
      />

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Sparkles className="text-primary h-4 w-4" />
            Your {terms.collection_plural}
            <Badge variant="secondary" className="tabular-nums">
              {sourceCollections.filter((s) => s.shared).length} / {sourceCollections.length} shared
            </Badge>
          </CardTitle>
          <CardDescription>
            Flip the toggle next to any manual, smart, TMDB, or MDBList{" "}
            {terms.collection_singular.toLowerCase()} in Silo to share it with this{" "}
            {terms.group_singular}. Titles outside a member&apos;s library or rating rules are
            skipped automatically.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          {sourceError && (
            <ErrorBanner message={sourceError} onRetry={() => void loadSourceCollections()} />
          )}

          {sourceLoading && sourceCollections.length === 0 ? (
            <div className="flex items-center justify-center gap-2 py-10 text-sm text-muted-foreground">
              <Loader2 className="h-4 w-4 animate-spin" />
              Loading {terms.collection_plural.toLowerCase()}...
            </div>
          ) : sourceCollections.length === 0 ? (
            <EmptyPanel
              icon={FolderHeart}
              title={`No ${terms.collection_plural.toLowerCase()} found yet`}
              description={`Create a manual, smart, or imported ${terms.collection_singular.toLowerCase()} in Silo first, then toggle it on here to share and keep it synced across your ${terms.group_singular}.`}
              action={
                !readOnly ? (
                  <Button asChild>
                    <a href="/collections">
                      Manage in Silo
                      <ExternalLink className="h-4 w-4" />
                    </a>
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <div className="space-y-3">
              {sourceCollections.map((item) => {
                const key = sourceKey(item);
                const isBusy = busySourceKeys.has(key);
                const isExpanded = expandedSourceKeys.has(key);
                const typeBadge = collectionTypeBadge(item.collection_type);
                const targetIds = item.target_sub_group_ids ?? [];
                const profileMode: CollectionTargetProfileMode =
                  item.target_profile_mode ?? "primary";
                const specificKeys = item.target_profile_keys ?? [];
                const mirrorCount = Object.keys(item.mirrors ?? {}).length;

                return (
                  <div
                    key={key}
                    className={cn(
                      "rounded-xl border p-4 transition-colors",
                      item.shared
                        ? "border-primary/25 bg-surface/90"
                        : "border-border bg-surface/40",
                    )}
                  >
                    <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate text-sm font-semibold">{item.name}</span>
                          <Badge variant={typeBadge.variant}>{typeBadge.label}</Badge>
                          <Badge variant="outline" className="tabular-nums">
                            {item.item_count} title{item.item_count === 1 ? "" : "s"}
                          </Badge>
                          {(isAdmin || uniqueSourceOwners > 1) && item.source_username && (
                            <Badge variant="ghost" className="text-muted-foreground text-[0.7rem]">
                              by {item.source_username}
                            </Badge>
                          )}
                        </div>
                        {item.description && (
                          <p className="text-muted-foreground line-clamp-2 text-xs">
                            {item.description}
                          </p>
                        )}
                      </div>

                      <div className="flex shrink-0 flex-wrap items-center gap-3">
                        {item.shared && item.bin_collection_id && (
                          <>
                            {!readOnly && (
                              <Button
                                size="sm"
                                variant="outline"
                                disabled={isBusy}
                                onClick={() =>
                                  void handleSyncBinCollection(
                                    item.bin_collection_id!,
                                    item.name,
                                    key,
                                  )
                                }
                              >
                                <RefreshCw
                                  className={`h-3.5 w-3.5 ${isBusy ? "animate-spin" : ""}`}
                                />
                                Sync Now
                              </Button>
                            )}
                            <Button
                              size="sm"
                              variant="ghost"
                              onClick={() => toggleExpandedSource(key)}
                            >
                              Sync Status ({mirrorCount})
                              {isExpanded ? (
                                <ChevronUp className="h-3.5 w-3.5" />
                              ) : (
                                <ChevronDown className="h-3.5 w-3.5" />
                              )}
                            </Button>
                          </>
                        )}

                        <div className="flex items-center gap-2 ps-1">
                          <Switch
                            id={`share-${key}`}
                            checked={item.shared}
                            disabled={readOnly || isBusy}
                            onCheckedChange={(checked) =>
                              void handleShareUpdate(item, {
                                enabled: checked,
                                cleanup_mirrors: !checked,
                              })
                            }
                          />
                          <Label
                            htmlFor={`share-${key}`}
                            className="cursor-pointer text-xs font-medium text-muted-foreground"
                          >
                            Share with {terms.group_singular}
                          </Label>
                        </div>
                      </div>
                    </div>

                    {/* Targeting & Home options when shared */}
                    {item.shared && (
                      <div className="border-border/60 mt-3 flex flex-wrap items-end justify-between gap-4 border-t pt-3">
                        <div className="flex flex-wrap items-end gap-4">
                          {/* Target subgroup */}
                          <div className="flex flex-col gap-1.5">
                            <Label className="text-muted-foreground text-[0.7rem] font-medium">
                              Target {terms.subgroup_singular}
                            </Label>
                            <div className="flex flex-wrap items-center gap-1.5">
                              <button
                                type="button"
                                disabled={readOnly || isBusy}
                                onClick={() =>
                                  void handleShareUpdate(item, { target_sub_group_ids: [] })
                                }
                                className={cn(
                                  "rounded-md border px-2.5 py-1 text-xs transition-colors",
                                  targetIds.length === 0
                                    ? "border-primary/40 bg-primary/15 text-foreground font-medium"
                                    : "border-border text-muted-foreground hover:text-foreground",
                                  readOnly && "cursor-not-allowed opacity-60",
                                )}
                              >
                                All {terms.group_singular} Members
                              </button>
                              {subGroups.map((sg) => {
                                const gid = Number(sg.id);
                                const active = targetIds.includes(gid);
                                return (
                                  <button
                                    key={sg.id}
                                    type="button"
                                    disabled={readOnly || isBusy}
                                    onClick={() => {
                                      const next = active
                                        ? targetIds.filter((x) => x !== gid)
                                        : [...targetIds, gid];
                                      void handleShareUpdate(item, { target_sub_group_ids: next });
                                    }}
                                    className={cn(
                                      "rounded-md border px-2.5 py-1 text-xs transition-colors",
                                      active
                                        ? "border-primary/40 bg-primary/15 text-foreground font-medium"
                                        : "border-border text-muted-foreground hover:text-foreground",
                                      readOnly && "cursor-not-allowed opacity-60",
                                    )}
                                  >
                                    {sg.name}
                                  </button>
                                );
                              })}
                            </div>
                          </div>

                          {/* Target Profiles */}
                          <div className="flex flex-col gap-1.5">
                            <Label
                              htmlFor={`col-profiles-${key}`}
                              className="text-muted-foreground text-[0.7rem] font-medium"
                            >
                              Profiles
                            </Label>
                            <div className="flex flex-wrap items-center gap-2">
                              <Select
                                value={profileMode}
                                disabled={readOnly || isBusy}
                                onValueChange={(v) => {
                                  const nextMode = v as CollectionTargetProfileMode;
                                  if (nextMode === "specific") {
                                    openProfilePicker(item);
                                    return;
                                  }
                                  if (nextMode !== profileMode) {
                                    void handleShareUpdate(item, {
                                      target_profile_mode: nextMode,
                                      target_profile_keys: [],
                                    });
                                  }
                                }}
                              >
                                <SelectTrigger
                                  id={`col-profiles-${key}`}
                                  className="h-8 w-[195px] text-xs"
                                >
                                  <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                  <SelectItem value="primary">Primary Profile</SelectItem>
                                  <SelectItem value="all">All Profiles</SelectItem>
                                  <SelectItem value="child">Restricted / Capped Profiles</SelectItem>
                                  <SelectItem value="specific">Specific Profiles</SelectItem>
                                </SelectContent>
                              </Select>

                              {profileMode === "specific" && (
                                <Button
                                  type="button"
                                  size="sm"
                                  variant="outline"
                                  disabled={readOnly || isBusy}
                                  onClick={() => openProfilePicker(item)}
                                  className="h-8 text-xs"
                                >
                                  <Users className="h-3.5 w-3.5" />
                                  Choose Profiles ({specificKeys.length} selected)
                                </Button>
                              )}
                            </div>
                          </div>
                        </div>

                        {!readOnly && canHomeSections && onOpenHomeLayout && (
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            className="text-muted-foreground hover:text-foreground h-8 gap-1.5 px-2.5 text-xs"
                            onClick={onOpenHomeLayout}
                          >
                            <LayoutTemplate className="h-3.5 w-3.5" />
                            Pin on Home Screen
                            <ArrowRight className="h-3.5 w-3.5" />
                          </Button>
                        )}
                      </div>
                    )}

                    {/* Expandable Per-Member Mirror Sync Status */}
                    {item.shared && isExpanded && (
                      <div className="border-border/60 bg-background/40 mt-3 rounded-lg border p-3">
                        <div className="text-muted-foreground mb-2 text-[0.6875rem] font-semibold tracking-wider uppercase">
                          Per-Member Mirror Sync Status
                        </div>
                        <MirrorStatusTable
                          mirrors={item.mirrors}
                          totalItems={item.item_count}
                        />
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </CardContent>
      </Card>

      {legacyCollections.length > 0 && !dismissedLegacy && (
        <Card className="border-warning/35 bg-warning/5">
          <CardHeader className="flex flex-row items-start justify-between gap-3 pb-3">
            <div className="flex items-start gap-2.5">
              <AlertTriangle className="text-warning-label mt-0.5 h-4 w-4 shrink-0" />
              <div className="space-y-1">
                <CardTitle className="text-sm">
                  Legacy Custom {terms.group_singular} {terms.collection_plural} (
                  {legacyCollections.length})
                </CardTitle>
                <CardDescription className="text-xs">
                  These older custom {terms.collection_plural.toLowerCase()} are not linked to a
                  native Silo source. You can remove them below (including their member mirrors) so
                  everything stays clean.
                </CardDescription>
              </div>
            </div>
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={`Dismiss legacy ${terms.collection_plural.toLowerCase()} notice`}
              onClick={() => setDismissedLegacy(true)}
            >
              <X className="h-3.5 w-3.5" />
            </Button>
          </CardHeader>
          <CardContent className="space-y-2">
            {legacyCollections.map((col) => (
              <div
                key={col.id}
                className="border-border/70 bg-background/60 flex flex-wrap items-center justify-between gap-3 rounded-lg border px-3 py-2"
              >
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="truncate text-xs font-semibold">{col.title}</span>
                    <Badge variant="outline" className="text-[0.65rem] tabular-nums">
                      {col.item_ids?.length ?? 0} title{(col.item_ids?.length ?? 0) === 1 ? "" : "s"}
                    </Badge>
                  </div>
                  {col.description && (
                    <p className="text-muted-foreground truncate text-[0.7rem]">
                      {col.description}
                    </p>
                  )}
                </div>
                {!readOnly && (
                  <Button
                    size="sm"
                    variant="outline"
                    className="text-destructive hover:text-destructive shrink-0"
                    disabled={deletingLegacyId === col.id}
                    onClick={() => void handleDeleteLegacyCollection(col.id, col.title)}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {deletingLegacyId === col.id ? "Removing..." : "Delete"}
                  </Button>
                )}
              </div>
            ))}
          </CardContent>
        </Card>
      )}
      {/* Specific Profiles Picker Dialog (non-auto-closing) */}
      <Dialog
        open={profilePickerItem !== null}
        onOpenChange={(open) => {
          if (!open && !savingProfilePicker) {
            setProfilePickerItem(null);
          }
        }}
      >
        <DialogContent className="flex max-h-[85vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-lg">
          <DialogHeader className="border-border shrink-0 border-b px-6 py-4">
            <DialogTitle className="flex items-center gap-2">
              <Users className="text-primary h-5 w-5 shrink-0" />
              Choose Target Profiles
            </DialogTitle>
            <DialogDescription>
              Select exactly which {terms.group_singular} member profiles should receive mirrors of{" "}
              <strong>
                {profilePickerItem?.name ?? `this ${terms.collection_singular.toLowerCase()}`}
              </strong>
              .
            </DialogDescription>
          </DialogHeader>

          <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-6 py-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Badge
                variant={draftProfileKeys.length > 0 ? "info" : "outline"}
                className="tabular-nums"
              >
                {draftProfileKeys.length} of {binProfiles.length} selected
              </Badge>
              {binProfiles.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={savingProfilePicker}
                    onClick={() => setDraftProfileKeys(binProfiles.map((p) => p.key))}
                  >
                    Select All
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={savingProfilePicker}
                    onClick={() =>
                      setDraftProfileKeys(
                        binProfiles.filter((p) => isProfileCappedOrChild(p)).map((p) => p.key),
                      )
                    }
                  >
                    Restricted / Capped
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    disabled={savingProfilePicker || draftProfileKeys.length === 0}
                    onClick={() => setDraftProfileKeys([])}
                  >
                    Clear
                  </Button>
                </div>
              )}
            </div>

            {profilesLoading && binProfiles.length === 0 ? (
              <div className="text-muted-foreground flex items-center justify-center gap-2 py-8 text-sm">
                <Loader2 className="h-4 w-4 animate-spin" />
                Loading {terms.group_singular} member profiles...
              </div>
            ) : groupedProfiles.length === 0 ? (
              <div className="border-border bg-surface/40 text-muted-foreground rounded-xl border p-6 text-center text-xs">
                No {terms.group_singular} member profiles were found yet.
              </div>
            ) : (
              <div className="flex flex-col gap-3">
                {groupedProfiles.map((group) => (
                  <div
                    key={group.userId}
                    className="border-border bg-surface/40 overflow-hidden rounded-xl border"
                  >
                    <div className="border-border/70 bg-surface/70 flex items-center justify-between gap-2 border-b px-3.5 py-2">
                      <span className="text-xs font-semibold">{group.username}</span>
                      {group.groupName && (
                        <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                          {group.groupName}
                        </Badge>
                      )}
                    </div>
                    <div className="divide-border/50 divide-y">
                      {group.profiles.map((prof) => {
                        const checked = draftProfileKeys.includes(prof.key);
                        const checkboxId = `col-pick-prof-${prof.key}`;
                        const ProfileIcon = isProfileCappedOrChild(prof) ? Shield : UserCircle;
                        return (
                          <div
                            key={prof.key}
                            className={cn(
                              "flex items-center gap-3 px-3.5 py-2.5 transition-colors",
                              checked ? "bg-primary/8" : "hover:bg-accent/40",
                            )}
                          >
                            <Checkbox
                              id={checkboxId}
                              checked={checked}
                              disabled={savingProfilePicker}
                              onCheckedChange={() => toggleDraftProfileKey(prof.key)}
                            />
                            <Label
                              htmlFor={checkboxId}
                              className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-xs font-medium"
                            >
                              <ProfileIcon
                                className={cn(
                                  "h-3.5 w-3.5 shrink-0",
                                  checked ? "text-primary" : "text-muted-foreground",
                                )}
                              />
                              <span className="truncate">{formatProfileOptionLabel(prof)}</span>
                            </Label>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>

          <DialogFooter className="border-border bg-card/95 shrink-0 border-t px-6 py-3.5">
            <Button
              type="button"
              variant="outline"
              disabled={savingProfilePicker}
              onClick={() => setProfilePickerItem(null)}
            >
              Cancel
            </Button>
            <Button
              type="button"
              disabled={savingProfilePicker || draftProfileKeys.length === 0}
              onClick={() => void handleSaveSpecificProfiles()}
            >
              {savingProfilePicker ? (
                <>
                  <Loader2 className="h-4 w-4 animate-spin" />
                  Saving...
                </>
              ) : (
                `Save Profiles (${draftProfileKeys.length})`
              )}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ShareShelfDialog
        open={shareShelfOpen}
        onOpenChange={setShareShelfOpen}
        overview={overview}
        isAdmin={isAdmin}
        initialCollections={sourceCollections}
        onCompleted={async () => {
          await Promise.all([loadSourceCollections(), onRefresh()]);
        }}
      />
    </div>
  );
}
