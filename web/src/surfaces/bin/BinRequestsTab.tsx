import {
  ArrowDown,
  ArrowUp,
  Bot,
  Check,
  CheckCircle2,
  Clock,
  Eye,
  Gift,
  Inbox,
  Info,
  MessageSquareQuote,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Unlock,
  X,
  XCircle,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, ApiError, getErrorMessage } from "@/api";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { SegmentedTabs, type SegmentedTabItem } from "@/components/ui/segmented-tabs";
import { Switch } from "@/components/ui/switch";
import { formatDateTime, formatRelativeTime } from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import { RequestAutoRuleDialog } from "@/surfaces/bin/RequestAutoRuleDialog";
import type {
  DecisionReceipt,
  HouseholdInboxItem,
  HouseholdInboxView,
  BinOverview,
  BinRequestView,
  RequestAutoPreviewMatch,
  RequestAutoPreviewResult,
  RequestAutoRule,
  RequestAutoRuleInput,
} from "@/types";

interface BinRequestsTabProps {
  overview: BinOverview;
  isAdmin: boolean;
  onRefresh: () => Promise<void> | void;
}

type InboxTypeFilter = "all" | "asks" | "media";
type InboxStatusFilter = "pending" | "resolved";
type RequestsSubTab = "inbox" | "rules";

function extractAlreadyDecidedReceipt(err: unknown): DecisionReceipt | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null;
  if (!err.data || err.data.already_decided !== true || !err.data.receipt) return null;
  return err.data.receipt as DecisionReceipt;
}

function decisionBadgeMeta(status: string) {
  switch (status.toLowerCase()) {
    case "approved":
      return { variant: "success" as const, label: "Approved", icon: CheckCircle2 };
    case "preapproved":
      return { variant: "info" as const, label: "Pre-approved", icon: CheckCircle2 };
    case "declined":
      return { variant: "dangerSoft" as const, label: "Declined", icon: XCircle };
    case "cancelled":
      return { variant: "secondary" as const, label: "Cancelled", icon: XCircle };
    case "pending":
    default:
      return { variant: "warning" as const, label: "Pending", icon: Clock };
  }
}

function mediaTypeLabel(mt: string | undefined): string {
  switch ((mt || "any").toLowerCase()) {
    case "movie":
      return "Movies Only";
    case "series":
      return "Series Only";
    default:
      return "Any Media";
  }
}

function formatRating(val: number): string {
  return Number.isInteger(val) ? val.toFixed(1) : val.toFixed(1);
}

function summarizeList(items: string[] | null | undefined, maxShown = 3): string {
  const clean = (items ?? []).filter((s) => s.trim().length > 0);
  if (clean.length === 0) return "";
  if (clean.length <= maxShown) return clean.join(", ");
  return `${clean.slice(0, maxShown).join(", ")} +${clean.length - maxShown}`;
}

interface ConditionPill {
  key: string;
  label: string;
  tone: "neutral" | "include" | "exclude";
}

function buildRuleConditionPills(rule: RequestAutoRule): ConditionPill[] {
  const pills: ConditionPill[] = [];

  if (rule.min_year && rule.max_year) {
    pills.push({ key: "year", label: `Year ${rule.min_year}–${rule.max_year}`, tone: "neutral" });
  } else if (rule.min_year) {
    pills.push({ key: "year-min", label: `Year ≥ ${rule.min_year}`, tone: "neutral" });
  } else if (rule.max_year) {
    pills.push({ key: "year-max", label: `Year ≤ ${rule.max_year}`, tone: "neutral" });
  }

  if (rule.min_rating && rule.max_rating) {
    pills.push({
      key: "rating",
      label: `TMDB ${formatRating(rule.min_rating)}–${formatRating(rule.max_rating)}★`,
      tone: "neutral",
    });
  } else if (rule.min_rating) {
    pills.push({
      key: "rating-min",
      label: `TMDB ≥ ${formatRating(rule.min_rating)}★`,
      tone: "neutral",
    });
  } else if (rule.max_rating) {
    pills.push({
      key: "rating-max",
      label: `TMDB ≤ ${formatRating(rule.max_rating)}★`,
      tone: "neutral",
    });
  }

  if (rule.min_vote_count && rule.min_vote_count > 0) {
    pills.push({
      key: "votes",
      label: `Votes ≥ ${rule.min_vote_count.toLocaleString()}`,
      tone: "neutral",
    });
  }

  if (rule.min_runtime_minutes && rule.max_runtime_minutes) {
    pills.push({
      key: "runtime",
      label: `Runtime ${rule.min_runtime_minutes}–${rule.max_runtime_minutes}m`,
      tone: "neutral",
    });
  } else if (rule.min_runtime_minutes) {
    pills.push({
      key: "runtime-min",
      label: `Runtime ≥ ${rule.min_runtime_minutes}m`,
      tone: "neutral",
    });
  } else if (rule.max_runtime_minutes) {
    pills.push({
      key: "runtime-max",
      label: `Runtime ≤ ${rule.max_runtime_minutes}m`,
      tone: "neutral",
    });
  }

  if (rule.min_seasons && rule.max_seasons) {
    pills.push({
      key: "seasons",
      label: `Seasons ${rule.min_seasons}–${rule.max_seasons}`,
      tone: "neutral",
    });
  } else if (rule.min_seasons) {
    pills.push({ key: "seasons-min", label: `Seasons ≥ ${rule.min_seasons}`, tone: "neutral" });
  } else if (rule.max_seasons) {
    pills.push({ key: "seasons-max", label: `Seasons ≤ ${rule.max_seasons}`, tone: "neutral" });
  }

  if (rule.anime_filter === "only_anime") {
    pills.push({ key: "anime", label: "Anime Only", tone: "include" });
  } else if (rule.anime_filter === "exclude_anime") {
    pills.push({ key: "anime", label: "Exclude Anime", tone: "exclude" });
  }

  const incGenres = rule.include_genres ?? [];
  if (incGenres.length > 0) {
    pills.push({
      key: "inc-genres",
      label: `Genres: ${summarizeList(incGenres)}`,
      tone: "include",
    });
  }

  const excGenres = rule.exclude_genres ?? [];
  if (excGenres.length > 0) {
    pills.push({
      key: "exc-genres",
      label: `Exclude Genres: ${summarizeList(excGenres)}`,
      tone: "exclude",
    });
  }

  const incCerts = rule.include_certifications ?? [];
  if (incCerts.length > 0) {
    pills.push({
      key: "inc-certs",
      label: `Rated: ${summarizeList(incCerts, 4)}`,
      tone: "include",
    });
  }

  const excCerts = rule.exclude_certifications ?? [];
  if (excCerts.length > 0) {
    pills.push({
      key: "exc-certs",
      label: `Not Rated: ${summarizeList(excCerts, 4)}`,
      tone: "exclude",
    });
  }

  const actors = rule.include_actors ?? [];
  if (actors.length > 0) {
    pills.push({
      key: "actors",
      label: `${actors.length === 1 ? "Actor" : "Actors"}: ${summarizeList(actors)}`,
      tone: "include",
    });
  }

  const directors = rule.include_directors ?? [];
  if (directors.length > 0) {
    pills.push({
      key: "directors",
      label: `${directors.length === 1 ? "Director" : "Directors"}: ${summarizeList(directors)}`,
      tone: "include",
    });
  }

  const studios = rule.include_studios ?? [];
  if (studios.length > 0) {
    pills.push({
      key: "studios",
      label: `${studios.length === 1 ? "Studio" : "Studios"}: ${summarizeList(studios)}`,
      tone: "include",
    });
  }

  const incKeywords = rule.include_keywords ?? [];
  if (incKeywords.length > 0) {
    pills.push({
      key: "inc-kw",
      label: `Keywords: ${summarizeList(incKeywords)}`,
      tone: "include",
    });
  }

  const excKeywords = rule.exclude_keywords ?? [];
  if (excKeywords.length > 0) {
    pills.push({
      key: "exc-kw",
      label: `Exclude Keywords: ${summarizeList(excKeywords)}`,
      tone: "exclude",
    });
  }

  const statuses = rule.release_statuses ?? [];
  if (statuses.length > 0) {
    pills.push({
      key: "statuses",
      label: `Status: ${summarizeList(statuses)}`,
      tone: "neutral",
    });
  }

  return pills;
}

function ruleToInput(
  rule: RequestAutoRule,
  overrides: Partial<RequestAutoRuleInput> = {},
): RequestAutoRuleInput {
  return {
    name: rule.name,
    enabled: rule.enabled,
    priority: rule.priority ?? 0,
    action: rule.action,
    scope_kind: rule.scope_kind,
    target_group_id: rule.target_group_id,
    target_user_id: rule.target_user_id,
    target_user_ids: rule.target_user_ids ? [...rule.target_user_ids] : undefined,
    target_profile_keys: rule.target_profile_keys ? [...rule.target_profile_keys] : undefined,
    media_type: rule.media_type,
    max_per_week: rule.max_per_week,
    decline_reason: rule.decline_reason,
    min_year: rule.min_year,
    max_year: rule.max_year,
    min_rating: rule.min_rating,
    max_rating: rule.max_rating,
    min_vote_count: rule.min_vote_count,
    min_runtime_minutes: rule.min_runtime_minutes,
    max_runtime_minutes: rule.max_runtime_minutes,
    min_seasons: rule.min_seasons,
    max_seasons: rule.max_seasons,
    anime_filter: rule.anime_filter,
    include_genres: [...(rule.include_genres ?? [])],
    exclude_genres: [...(rule.exclude_genres ?? [])],
    include_certifications: [...(rule.include_certifications ?? [])],
    exclude_certifications: [...(rule.exclude_certifications ?? [])],
    include_actors: [...(rule.include_actors ?? [])],
    include_directors: [...(rule.include_directors ?? [])],
    include_studios: [...(rule.include_studios ?? [])],
    include_keywords: [...(rule.include_keywords ?? [])],
    exclude_keywords: [...(rule.exclude_keywords ?? [])],
    release_statuses: [...(rule.release_statuses ?? [])],
    ...overrides,
  };
}

function buildPreviewMetadataSummary(match: RequestAutoPreviewMatch): string {
  return match.metadata_summary?.trim() ?? "";
}

function getPreviewReasons(match: RequestAutoPreviewMatch): string[] {
  return (match.matched_reasons ?? []).filter((r) => r.trim().length > 0);
}

export function BinRequestsTab({ overview, isAdmin, onRefresh }: BinRequestsTabProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canRequestsModerateScope = hasCap("requests_moderate");
  const { bin, parent_group: parentGroup } = overview;
  const subGroups = useMemo(() => overview.sub_groups ?? [], [overview.sub_groups]);
  const members = useMemo(() => overview.members ?? [], [overview.members]);
  const readOnly = overview.read_only_profile;
  const isHelper = overview.viewer_role === "helper";
  const canModerate = !readOnly && canRequestsModerateScope && (isAdmin || bin.allow_request_moderation);
  const canResolveAsks = !readOnly;
  const canManageAutoRules = canModerate && !isHelper;

  const [activeTab, setActiveTab] = useState<RequestsSubTab>("inbox");
  const [inbox, setInbox] = useState<HouseholdInboxView | null>(null);
  const [inboxTypeFilter, setInboxTypeFilter] = useState<InboxTypeFilter>("all");
  const [inboxStatusFilter, setInboxStatusFilter] = useState<InboxStatusFilter>("pending");
  const [askReplyNotes, setAskReplyNotes] = useState<Record<string, string>>({});
  const [rewardMinutesByItem, setRewardMinutesByItem] = useState<Record<string, string>>({});
  const [busyItemId, setBusyItemId] = useState<string | null>(null);

  const [rules, setRules] = useState<RequestAutoRule[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const requestIdRef = useRef(0);

  const [declineTarget, setDeclineTarget] = useState<BinRequestView | null>(null);
  const [declineReason, setDeclineReason] = useState("");
  const [declineBusy, setDeclineBusy] = useState(false);

  // Auto-moderation rule states
  const [ruleDialogOpen, setRuleDialogOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<RequestAutoRule | null>(null);
  const [deletingRule, setDeletingRule] = useState<RequestAutoRule | null>(null);
  const [deleteRuleBusy, setDeleteRuleBusy] = useState(false);
  const [busyRuleId, setBusyRuleId] = useState<string | null>(null);
  const [reordering, setReordering] = useState(false);
  const [runningRules, setRunningRules] = useState(false);

  // Dry-run preview states
  const [previewingRules, setPreviewingRules] = useState(false);
  const [previewResult, setPreviewResult] = useState<RequestAutoPreviewResult | null>(null);
  const [previewError, setPreviewError] = useState<string | null>(null);

  const canViewAutoRules =
    canRequestsModerateScope && !isHelper && (isAdmin || bin.allow_request_moderation);

  useEffect(() => {
    if (!canRequestsModerateScope) {
      if (activeTab === "rules") setActiveTab("inbox");
      if (inboxTypeFilter === "media") setInboxTypeFilter("all");
    }
  }, [canRequestsModerateScope, activeTab, inboxTypeFilter]);

  const load = useCallback(async () => {
    const reqId = ++requestIdRef.current;
    setLoading(true);
    setError(null);
    try {
      const [inboxRes, rulesRes] = await Promise.all([
        api.getBinInbox(bin.id),
        canViewAutoRules
          ? api.listRequestAutoRules(bin.id).catch(() => [] as RequestAutoRule[])
          : Promise.resolve([] as RequestAutoRule[]),
      ]);
      if (reqId !== requestIdRef.current) return;
      setInbox(inboxRes);
      setRules(rulesRes);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      setError(getErrorMessage(err, `Failed to load ${terms.approval_inbox}.`));
    } finally {
      if (reqId === requestIdRef.current) {
        setLoading(false);
      }
    }
  }, [bin.id, canViewAutoRules, terms.approval_inbox]);

  useEffect(() => {
    setInbox(null);
    setAskReplyNotes({});
    setRules([]);
    setPreviewResult(null);
    setPreviewError(null);
    void load();
    return () => {
      requestIdRef.current += 1;
    };
  }, [load]);

  const applyAlreadyDecidedReceipt = useCallback((itemId: string, receipt: DecisionReceipt) => {
    setInbox((prev) => {
      if (!prev) return prev;
      let removedPending = false;
      const items = (prev.items ?? []).map((item) => {
        if (item.id !== itemId) return item;
        if (item.status === "pending") removedPending = true;
        return {
          ...item,
          status: receipt.decision,
          can_decide: false,
          receipt,
        };
      });
      return {
        ...prev,
        items,
        pending_count: removedPending ? Math.max(0, prev.pending_count - 1) : prev.pending_count,
        resolved_count: removedPending ? prev.resolved_count + 1 : prev.resolved_count,
      };
    });
  }, []);

  const sortedRules = useMemo(() => {
    return rules
      .map((rule, idx) => ({ rule, idx }))
      .sort((a, b) => {
        const pa = a.rule.priority ?? a.idx + 1;
        const pb = b.rule.priority ?? b.idx + 1;
        if (pa !== pb) return pa - pb;
        return a.idx - b.idx;
      })
      .map((entry) => entry.rule);
  }, [rules]);

  const nextPriority = useMemo(() => {
    const maxP = sortedRules.reduce((max, r, i) => Math.max(max, r.priority ?? i + 1), 0);
    return maxP + 1;
  }, [sortedRules]);

  const groupNameById = useMemo(() => {
    const map = new Map<number, string>();
    map.set(Number(parentGroup.id), parentGroup.name);
    for (const sg of subGroups) map.set(Number(sg.id), sg.name);
    return map;
  }, [parentGroup, subGroups]);

  const memberNameById = useMemo(() => {
    const map = new Map<number, string>();
    for (const m of members) map.set(Number(m.id), m.username);
    return map;
  }, [members]);

  function scopeLabel(rule: RequestAutoRule): string {
    if (rule.scope_kind === "sub_group") {
      const isMainBinGroup = rule.target_group_id === Number(parentGroup.id);
      const lbl =
        rule.target_label ||
        (rule.target_group_id ? groupNameById.get(rule.target_group_id) : undefined) ||
        `Group #${rule.target_group_id ?? "?"}`;
      return isMainBinGroup ? `Group: ${lbl}` : `${terms.subgroup_singular}: ${lbl}`;
    }
    if (rule.scope_kind === "user") {
      const uids =
        rule.target_user_ids && rule.target_user_ids.length > 0
          ? rule.target_user_ids
          : rule.target_user_id
            ? [rule.target_user_id]
            : [];
      if (uids.length > 1) {
        const names = uids.map((uid) => memberNameById.get(uid) || `User #${uid}`);
        return `Users: ${summarizeList(names, 3)}`;
      }
      const singleUid = uids[0];
      const lbl =
        rule.target_label ||
        (singleUid ? memberNameById.get(singleUid) : undefined) ||
        `User #${singleUid ?? "?"}`;
      return `User: ${lbl}`;
    }
    if (rule.scope_kind === "profile") {
      const keys = rule.target_profile_keys ?? [];
      const lbl =
        rule.target_label?.trim() ||
        (keys.length > 1
          ? `${keys.length} profiles`
          : keys[0] || "Selected Profiles");
      return /^profiles?:/i.test(lbl) ? lbl : `Profile: ${lbl}`;
    }
    return "Entire Bin";
  }

  const allInboxItems = useMemo(() => inbox?.items ?? [], [inbox?.items]);

  const inboxCounts = useMemo(() => {
    let pending = 0;
    let resolved = 0;
    let asksTotal = 0;
    let mediaTotal = 0;
    for (const item of allInboxItems) {
      const isPending = item.status === "pending";
      if (isPending) pending++;
      else resolved++;
      if (
        (inboxStatusFilter === "pending" && isPending) ||
        (inboxStatusFilter === "resolved" && !isPending)
      ) {
        if (item.item_kind === "media_request") mediaTotal++;
        else asksTotal++;
      }
    }
    return { pending, resolved, asksTotal, mediaTotal, allForStatus: asksTotal + mediaTotal };
  }, [allInboxItems, inboxStatusFilter]);

  const visibleInboxItems = useMemo(() => {
    return allInboxItems.filter((item) => {
      const isPending = item.status === "pending";
      if (inboxStatusFilter === "pending" && !isPending) return false;
      if (inboxStatusFilter === "resolved" && isPending) return false;
      if (inboxTypeFilter === "asks" && item.item_kind === "media_request") return false;
      if (inboxTypeFilter === "media" && item.item_kind !== "media_request") return false;
      return true;
    });
  }, [allInboxItems, inboxStatusFilter, inboxTypeFilter]);

  async function handleApproveInboxItem(item: HouseholdInboxItem) {
    setBusyItemId(item.id);
    try {
      if (item.item_kind === "media_request") {
        await api.approveBinRequest(bin.id, item.id);
        toast.success(
          inbox?.moderation_mode === "two_stage_preapproval" && !isAdmin
            ? `Pre-approved "${item.title}" for server admin review.`
            : `Approved request for "${item.title}".`,
        );
      } else if (item.item_kind === "reward_request_ask") {
        const managerNote = (askReplyNotes[item.id] ?? "").trim();
        const rawMins = Number.parseInt(rewardMinutesByItem[item.id] ?? "15", 10);
        const rewardMins = Number.isFinite(rawMins) && rawMins >= 5 && rawMins <= 360 ? rawMins : 15;
        const approved = await api.approveBinMemberAsk(bin.id, item.id, {
          reward_minutes: rewardMins,
          ...(managerNote ? { manager_note: managerNote } : {}),
        });
        const credited = approved.credited_minutes ?? rewardMins;
        toast.success(
          `Credited +${credited}m ${terms.reward.toLowerCase()} to ${item.profile_name || item.requester_username}'s ${terms.time_bank}.`,
        );
        setAskReplyNotes((prev) => {
          const next = { ...prev };
          delete next[item.id];
          return next;
        });
        setRewardMinutesByItem((prev) => {
          const next = { ...prev };
          delete next[item.id];
          return next;
        });
      } else {
        const managerNote = (askReplyNotes[item.id] ?? "").trim();
        await api.approveBinMemberAsk(
          bin.id,
          item.id,
          managerNote ? { manager_note: managerNote } : {},
        );
        toast.success(
          item.item_kind === "extra_time_ask"
            ? `Approved +${item.requested_minutes ?? 30}m extra time for ${item.profile_name || item.requester_username}.`
            : `Granted ${item.duration_hours ?? 24}h title pass for "${item.title}".`,
        );
        setAskReplyNotes((prev) => {
          const next = { ...prev };
          delete next[item.id];
          return next;
        });
      }
      setPreviewResult(null);
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      const alreadyReceipt = extractAlreadyDecidedReceipt(err);
      if (alreadyReceipt) {
        applyAlreadyDecidedReceipt(item.id, alreadyReceipt);
        toast.info(
          `Already ${alreadyReceipt.decision} by ${alreadyReceipt.decided_by_username}.`,
        );
      } else {
        toast.error(getErrorMessage(err, "Failed to approve request."));
      }
    } finally {
      setBusyItemId(null);
    }
  }

  async function handleDeclineAskItem(item: HouseholdInboxItem) {
    setBusyItemId(item.id);
    try {
      const managerNote = (askReplyNotes[item.id] ?? "").trim();
      await api.declineBinMemberAsk(
        bin.id,
        item.id,
        managerNote ? { manager_note: managerNote } : {},
      );
      toast.success(`Declined ask from ${item.profile_name || item.requester_username}.`);
      setAskReplyNotes((prev) => {
        const next = { ...prev };
        delete next[item.id];
        return next;
      });
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      const alreadyReceipt = extractAlreadyDecidedReceipt(err);
      if (alreadyReceipt) {
        applyAlreadyDecidedReceipt(item.id, alreadyReceipt);
        toast.info(
          `Already ${alreadyReceipt.decision} by ${alreadyReceipt.decided_by_username}.`,
        );
      } else {
        toast.error(getErrorMessage(err, "Failed to decline member ask."));
      }
    } finally {
      setBusyItemId(null);
    }
  }

  async function handleDeclineSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!declineTarget) return;
    setDeclineBusy(true);
    try {
      await api.declineBinRequest(bin.id, declineTarget.id, declineReason.trim());
      toast.success(`Declined request for "${declineTarget.title}".`);
      setDeclineTarget(null);
      setDeclineReason("");
      setPreviewResult(null);
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      const alreadyReceipt = extractAlreadyDecidedReceipt(err);
      if (alreadyReceipt) {
        applyAlreadyDecidedReceipt(declineTarget.id, alreadyReceipt);
        setDeclineTarget(null);
        setDeclineReason("");
        toast.info(
          `Already ${alreadyReceipt.decision} by ${alreadyReceipt.decided_by_username}.`,
        );
      } else {
        toast.error(getErrorMessage(err, "Failed to decline request."));
      }
    } finally {
      setDeclineBusy(false);
    }
  }

  async function handleToggleRuleEnabled(rule: RequestAutoRule, nextEnabled: boolean) {
    setBusyRuleId(rule.id);
    try {
      await api.updateRequestAutoRule(bin.id, rule.id, ruleToInput(rule, { enabled: nextEnabled }));
      toast.success(
        nextEnabled ? `Enabled auto-rule "${rule.name}".` : `Disabled auto-rule "${rule.name}".`,
      );
      setPreviewResult(null);
      await load();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update auto-rule."));
    } finally {
      setBusyRuleId(null);
    }
  }

  async function handleMoveRule(index: number, direction: -1 | 1) {
    const targetIndex = index + direction;
    if (targetIndex < 0 || targetIndex >= sortedRules.length) return;

    const nextOrder = [...sortedRules];
    const [moved] = nextOrder.splice(index, 1);
    nextOrder.splice(targetIndex, 0, moved);

    const updates = nextOrder
      .map((r, i) => ({ rule: r, nextPriority: i + 1 }))
      .filter(({ rule, nextPriority: np }) => (rule.priority ?? 0) !== np);

    if (updates.length === 0) return;

    setReordering(true);
    try {
      for (const { rule, nextPriority: np } of updates) {
        await api.updateRequestAutoRule(bin.id, rule.id, ruleToInput(rule, { priority: np }));
      }
      toast.success(`Moved "${moved.name}" to priority #${targetIndex + 1}.`);
      setPreviewResult(null);
      await load();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to reorder auto-moderation rules."));
      await load();
    } finally {
      setReordering(false);
    }
  }

  async function handlePreviewRules() {
    setPreviewingRules(true);
    setPreviewError(null);
    try {
      const res = await api.previewRequestAutoRules(bin.id);
      setPreviewResult(res);
    } catch (err) {
      const msg = getErrorMessage(err, "Failed to preview auto-moderation matches.");
      setPreviewError(msg);
      toast.error(msg);
    } finally {
      setPreviewingRules(false);
    }
  }

  async function handleRunRulesNow() {
    setRunningRules(true);
    try {
      const res = await api.runRequestAutoRulesNow(bin.id);
      const parts: string[] = [];
      if (res.approved > 0) parts.push(`${res.approved} approved`);
      if (res.declined > 0) parts.push(`${res.declined} declined`);
      if (parts.length > 0) {
        toast.success(
          `Auto-rules evaluated ${res.checked} pending request(s): ${parts.join(", ")}.`,
        );
      } else {
        toast.info(
          `Checked ${res.checked} pending request${res.checked === 1 ? "" : "s"} — no auto-rules matched.`,
        );
      }
      setPreviewResult(null);
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to run auto-moderation rules."));
    } finally {
      setRunningRules(false);
    }
  }

  async function handleConfirmDeleteRule() {
    if (!deletingRule) return;
    setDeleteRuleBusy(true);
    try {
      await api.deleteRequestAutoRule(bin.id, deletingRule.id);
      toast.success(`Deleted auto-rule "${deletingRule.name}".`);
      setDeletingRule(null);
      setPreviewResult(null);
      await load();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to delete auto-rule."));
    } finally {
      setDeleteRuleBusy(false);
    }
  }

  if (loading && !inbox && rules.length === 0) {
    return <LoadingView label="Loading Bin approvals..." />;
  }

  const pendingTotalCount = inbox?.pending_count ?? inboxCounts.pending;
  const enabledRulesCount = rules.filter((r) => r.enabled).length;
  const isTwoStageMode = inbox?.moderation_mode === "two_stage_preapproval" && !isAdmin;

  const sectionTabs: SegmentedTabItem<RequestsSubTab>[] = [
    {
      value: "inbox",
      label: "Pending Approvals",
      icon: Inbox,
      badge: pendingTotalCount,
      badgeVariant: "primary",
    },
  ];
  if (canViewAutoRules) {
    sectionTabs.push({
      value: "rules",
      label: "Advanced: Auto-Rules",
      icon: Sparkles,
      badge: rules.length,
    });
  }

  const inboxStatusTabs: ReadonlyArray<SegmentedTabItem<InboxStatusFilter>> = [
    {
      value: "pending",
      label: "Pending",
      badge: inboxCounts.pending,
      badgeVariant: "warning",
    },
    {
      value: "resolved",
      label: "Resolved",
      badge: inboxCounts.resolved,
    },
  ];

  const inboxTypeTabs: SegmentedTabItem<InboxTypeFilter>[] = [
    { value: "all", label: "All", badge: inboxCounts.allForStatus },
    { value: "asks", label: "Time & Title Asks", badge: inboxCounts.asksTotal },
  ];
  if (canRequestsModerateScope) {
    inboxTypeTabs.push({ value: "media", label: "Media Requests", badge: inboxCounts.mediaTotal });
  }

  const previewMatches = previewResult?.items ?? [];
  const previewApproveCount = previewMatches.filter(
    (m) => (m.action || "").toLowerCase() === "approve",
  ).length;
  const previewDeclineCount = previewMatches.filter(
    (m) => (m.action || "").toLowerCase() === "decline",
  ).length;
  const previewManualCount = Math.max(
    0,
    previewMatches.length - previewApproveCount - previewDeclineCount,
  );
  const previewHasDraftMatches = previewMatches.some(
    (m) => Boolean(m.matched_rule_id) && m.matched_rule_enabled === false,
  );

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{bin.name}</Badge>
            {enabledRulesCount > 0 && (
              <Badge variant="info" className="tabular-nums">
                <Bot className="h-3 w-3" />
                {enabledRulesCount} auto-rule{enabledRulesCount === 1 ? "" : "s"} active
              </Badge>
            )}
          </div>
        }
        title={terms.approval_inbox}
        subtitle={`Approve extra screen time, ${terms.reward.toLowerCase()}, or ${terms.pass_singular.toLowerCase()} asks from My ${terms.group_singular}, review media requests, and automate routine moderation.`}
        actions={
          <Button variant="outline" onClick={() => void load()} disabled={loading}>
            <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
            Refresh
          </Button>
        }
      />

      {error && <ErrorBanner message={error} onRetry={() => void load()} />}

      <SegmentedTabs
        items={sectionTabs}
        value={activeTab}
        onValueChange={setActiveTab}
        ariaLabel="Requests and auto-moderation sections"
      />

      {activeTab === "inbox" && (
        <div className="space-y-4">
          {!bin.allow_request_moderation && !isAdmin && (
            <div className="border-warning/30 bg-warning/10 text-warning-label rounded-xl border px-4 py-3 text-xs">
              Media request moderation is currently disabled for this Bin. You can still approve
              extra screen time and title pass asks below.
            </div>
          )}

          {isTwoStageMode && (
            <div className="border-info/30 bg-info/10 text-info-label flex items-start gap-2 rounded-xl border px-4 py-2.5 text-xs">
              <Info className="mt-0.5 h-4 w-4 shrink-0" />
              <span>
                <strong>Two-stage media approval is active:</strong> approving a media request
                records a Bin <strong>Pre-approval</strong> for server admin review.
              </span>
            </div>
          )}

          <Card className={cn(inboxCounts.pending > 0 && "border-warning/35")}>
            <CardHeader className="flex flex-col gap-3">
              <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div>
                  <CardTitle className="flex flex-wrap items-center gap-2">
                    <Inbox className="text-primary h-4 w-4" />
                    {terms.approval_inbox}
                    {inboxCounts.pending > 0 && (
                      <Badge variant="warning" className="tabular-nums">
                        {inboxCounts.pending} waiting
                      </Badge>
                    )}
                  </CardTitle>
                  <CardDescription>
                    Shared queue for extra screen time, {terms.pass_plural.toLowerCase()}, and media
                    requests — once any {terms.manager_role.toLowerCase()} or{" "}
                    {terms.helper_role.toLowerCase()} decides, everyone sees the committed receipt.
                  </CardDescription>
                </div>

                <SegmentedTabs
                  size="sm"
                  items={inboxStatusTabs}
                  value={inboxStatusFilter}
                  onValueChange={setInboxStatusFilter}
                  ariaLabel="Filter inbox by status"
                />
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-3">
                <SegmentedTabs
                  size="sm"
                  items={inboxTypeTabs}
                  value={inboxTypeFilter}
                  onValueChange={setInboxTypeFilter}
                  ariaLabel="Filter inbox by request type"
                />
                <span className="text-muted-foreground text-xs">
                  In-app alerts notify {terms.manager_role}s and {terms.helper_role}s automatically
                  — no webhooks required.
                </span>
              </div>
            </CardHeader>

            <CardContent>
              {visibleInboxItems.length === 0 ? (
                <EmptyPanel
                  icon={Inbox}
                  title={
                    inboxStatusFilter === "pending"
                      ? "No pending approvals"
                      : "No resolved approvals yet"
                  }
                  description={
                    inboxStatusFilter === "pending"
                      ? "When anyone in this Bin asks for extra time, a title pass, or a new movie/show, it will appear right here."
                      : "Completed approvals and declines with decision receipts appear here."
                  }
                />
              ) : (
                <div className="space-y-3">
                  {visibleInboxItems.map((item) => {
                    const isPending = item.status === "pending";
                    const isMedia = item.item_kind === "media_request";
                    const isExtraTime = item.item_kind === "extra_time_ask";
                    const isRewardRequest = item.item_kind === "reward_request_ask";
                    const isBusy = busyItemId === item.id;
                    const chosenRewardMins = Math.max(
                      5,
                      Math.min(
                        360,
                        Number.parseInt(rewardMinutesByItem[item.id] ?? "15", 10) || 15,
                      ),
                    );
                    const curBankBal = item.current_bank_balance ?? 0;
                    const maxBankBal = item.max_bank_balance ?? 180;
                    const projectedCredit = Math.max(
                      0,
                      Math.min(curBankBal + chosenRewardMins, maxBankBal) - curBankBal,
                    );
                    const rewardClamped = isRewardRequest && projectedCredit < chosenRewardMins;
                    const badgeMeta = decisionBadgeMeta(item.status);
                    const StatusIcon = badgeMeta.icon;
                    const whoLabel =
                      item.profile_name &&
                      item.profile_name.trim().toLowerCase() !==
                        item.requester_username.trim().toLowerCase()
                        ? `${item.profile_name} (${item.requester_username})`
                        : item.profile_name || item.requester_username;

                    const canAct =
                      isPending &&
                      item.can_decide &&
                      (isMedia ? canModerate : canResolveAsks);

                    return (
                      <div
                        key={`${item.item_kind}:${item.id}`}
                        className={cn(
                          "flex flex-col gap-3 rounded-xl border p-4 transition-colors",
                          isPending
                            ? "border-warning/35 bg-surface/80"
                            : "border-border/70 bg-surface/40",
                        )}
                      >
                        <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
                          <div className="min-w-0 flex-1 space-y-2">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-sm font-semibold">{whoLabel}</span>
                              {isExtraTime ? (
                                <Badge variant="info" className="tabular-nums">
                                  <Clock className="h-3 w-3" />+{item.requested_minutes ?? 30}m Extra
                                  Time
                                </Badge>
                              ) : isRewardRequest ? (
                                <Badge variant="success" className="tabular-nums">
                                  <Gift className="h-3 w-3" />
                                  Reward Request
                                </Badge>
                              ) : isMedia ? (
                                <Badge variant="secondary" className="capitalize">
                                  <Inbox className="h-3 w-3" />
                                  {item.media_type || "Media"} Request
                                </Badge>
                              ) : (
                                <Badge variant="warning" className="tabular-nums">
                                  <Unlock className="h-3 w-3" />
                                  {item.duration_hours ?? 24}h Title Pass
                                </Badge>
                              )}
                              {!isPending && (
                                <Badge variant={badgeMeta.variant}>
                                  <StatusIcon className="h-3 w-3" />
                                  {badgeMeta.label}
                                </Badge>
                              )}
                              {isMedia && item.media_request?.progress?.stage_label && (
                                <Badge
                                  variant={
                                    item.media_request.progress.stage === "ready"
                                      ? "success"
                                      : item.media_request.progress.stage === "getting_title" ||
                                          item.media_request.progress.stage ===
                                            "partially_available"
                                        ? "info"
                                        : item.media_request.progress.stage === "failed" ||
                                            item.media_request.progress.stage === "declined"
                                          ? "dangerSoft"
                                          : "outline"
                                  }
                                  className="text-[0.68rem]"
                                  title={item.media_request.progress.stage_detail}
                                >
                                  {item.media_request.progress.stage_label}
                                </Badge>
                              )}
                              {isMedia && (item.media_request?.follower_count ?? 0) > 0 && (
                                <Badge variant="secondary" className="text-[0.65rem] tabular-nums">
                                  {item.media_request?.follower_count} following
                                </Badge>
                              )}
                              {item.created_at && (
                                <span
                                  className="text-muted-foreground text-xs tabular-nums"
                                  title={formatDateTime(item.created_at)}
                                >
                                  {formatRelativeTime(item.created_at)}
                                </span>
                              )}
                            </div>

                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-foreground text-sm font-semibold">
                                {item.title}
                              </span>
                              {item.subtitle && (
                                <span className="text-muted-foreground text-xs">
                                  · {item.subtitle}
                                </span>
                              )}
                            </div>

                            {item.note?.trim() && (
                              <div className="border-border/70 bg-background/70 text-muted-foreground flex items-start gap-2 rounded-lg border px-3 py-2 text-xs italic">
                                <MessageSquareQuote className="mt-0.5 h-3.5 w-3.5 shrink-0 not-italic opacity-70" />
                                <span>&ldquo;{item.note.trim()}&rdquo;</span>
                              </div>
                            )}

                            {/* Rich Decision Receipt (HH-04) */}
                            {item.receipt && (
                              <div className="border-border/70 bg-background/60 flex flex-col gap-1 rounded-lg border px-3 py-2 text-xs">
                                <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
                                  <span className="font-semibold capitalize text-foreground">
                                    {item.receipt.decision === "preapproved"
                                      ? "Pre-approved"
                                      : item.receipt.decision}{" "}
                                    by {item.receipt.decided_by_username || terms.manager_role}
                                  </span>
                                  {item.receipt.decided_at && (
                                    <span
                                      className="text-muted-foreground tabular-nums"
                                      title={formatDateTime(item.receipt.decided_at)}
                                    >
                                      · {formatRelativeTime(item.receipt.decided_at)}
                                    </span>
                                  )}
                                  {item.receipt.effective_result && (
                                    <span className="text-foreground/90">
                                      · {item.receipt.effective_result}
                                    </span>
                                  )}
                                </div>
                                {item.receipt.caveat && (
                                  <p className="text-warning-label flex items-center gap-1.5 text-[0.72rem]">
                                    <Info className="h-3.5 w-3.5 shrink-0" />
                                    <span>{item.receipt.caveat}</span>
                                  </p>
                                )}
                                {item.receipt.reply_note && (
                                  <p className="text-muted-foreground">
                                    Note: &ldquo;{item.receipt.reply_note}&rdquo;
                                  </p>
                                )}
                              </div>
                            )}
                          </div>

                          {/* Action controls for pending items */}
                          {canAct && (
                            <div className="flex shrink-0 flex-col gap-2 lg:w-80">
                              {isRewardRequest && (
                                <div className="border-border/70 bg-background/75 space-y-2 rounded-lg border p-2.5">
                                  <div className="flex flex-wrap items-center gap-1.5">
                                    {[15, 30, 60].map((m) => (
                                      <Button
                                        key={m}
                                        type="button"
                                        size="xs"
                                        variant={chosenRewardMins === m ? "default" : "outline"}
                                        disabled={isBusy}
                                        onClick={() =>
                                          setRewardMinutesByItem((prev) => ({
                                            ...prev,
                                            [item.id]: String(m),
                                          }))
                                        }
                                      >
                                        +{m}m
                                      </Button>
                                    ))}
                                    <Input
                                      type="number"
                                      min={5}
                                      max={360}
                                      value={rewardMinutesByItem[item.id] ?? "15"}
                                      onChange={(e) =>
                                        setRewardMinutesByItem((prev) => ({
                                          ...prev,
                                          [item.id]: e.target.value,
                                        }))
                                      }
                                      disabled={isBusy}
                                      aria-label="Custom reward minutes"
                                      className="h-7 w-20 text-xs tabular-nums"
                                    />
                                  </div>
                                  {rewardClamped && (
                                    <p className="text-warning-label text-[0.7rem]">
                                      Will credit <strong>+{projectedCredit}m</strong> (clamped from
                                      +{chosenRewardMins}m by {maxBankBal}m cap).
                                    </p>
                                  )}
                                </div>
                              )}
                              {!isMedia && (
                                <Input
                                  value={askReplyNotes[item.id] ?? ""}
                                  onChange={(e) =>
                                    setAskReplyNotes((prev) => ({
                                      ...prev,
                                      [item.id]: e.target.value,
                                    }))
                                  }
                                  placeholder="Optional reply note..."
                                  maxLength={200}
                                  disabled={isBusy}
                                  className="h-8 text-xs"
                                />
                              )}
                              <div className="flex flex-wrap items-center justify-end gap-2">
                                <Button
                                  size="sm"
                                  disabled={isBusy}
                                  onClick={() => void handleApproveInboxItem(item)}
                                >
                                  <Check className="h-3.5 w-3.5" />
                                  {isMedia
                                    ? isTwoStageMode
                                      ? "Pre-approve"
                                      : "Approve"
                                    : isRewardRequest
                                      ? `Approve Reward (+${projectedCredit}m)`
                                      : isExtraTime
                                        ? `Approve +${item.requested_minutes ?? 30}m`
                                        : `Grant ${item.duration_hours ?? 24}h Pass`}
                                </Button>
                                <Button
                                  size="sm"
                                  variant="outline"
                                  className="text-destructive hover:text-destructive"
                                  disabled={isBusy}
                                  onClick={() => {
                                    if (isMedia && item.media_request) {
                                      setDeclineTarget(item.media_request);
                                      setDeclineReason("");
                                    } else {
                                      void handleDeclineAskItem(item);
                                    }
                                  }}
                                >
                                  <X className="h-3.5 w-3.5" />
                                  Decline
                                </Button>
                              </div>
                            </div>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      )}

      {/* TAB: Smart Auto-Moderation Rules */}
      {activeTab === "rules" && (
        <div className="space-y-6">
          {!bin.allow_request_moderation && !isAdmin && (
            <div className="border-warning/30 bg-warning/10 text-warning-label rounded-xl border px-4 py-3 text-xs">
              Request moderation is currently disabled for this Bin. You can inspect auto-rules,
              but only a server administrator can modify or run them.
            </div>
          )}

          <Card>
            <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <Bot className="text-primary h-4 w-4" />
                  Smart Auto-Moderation Rules
                  {sortedRules.length > 0 && (
                    <Badge variant="outline" className="tabular-nums">
                      {sortedRules.length}
                    </Badge>
                  )}
                </CardTitle>
                <CardDescription>
                  Evaluated in priority order (#1 first). Filter by year, TMDB rating, genres,
                  content certifications, actors, directors, studios, runtime, seasons, or
                  keywords.
                </CardDescription>
              </div>
              {canManageAutoRules && (
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={previewingRules || sortedRules.length === 0}
                    onClick={() => void handlePreviewRules()}
                  >
                    <Eye className="h-3.5 w-3.5" />
                    {previewingRules ? "Previewing..." : "Dry-Run Preview"}
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={runningRules || sortedRules.length === 0}
                    onClick={() => void handleRunRulesNow()}
                  >
                    <Play className="h-3.5 w-3.5" />
                    {runningRules ? "Running..." : "Run Rules Now"}
                  </Button>
                  <Button
                    size="sm"
                    onClick={() => {
                      setEditingRule(null);
                      setRuleDialogOpen(true);
                    }}
                  >
                    <Plus className="h-4 w-4" />
                    Add Auto-Rule
                  </Button>
                </div>
              )}
            </CardHeader>
        <CardContent className="space-y-4">
          {isHelper && !readOnly && (
            <div className="border-info/30 bg-info/10 text-info-label flex items-start gap-2.5 rounded-xl border px-3.5 py-2.5 text-xs">
              <Info className="mt-0.5 h-4 w-4 shrink-0" />
              <span>
                Viewing Auto-Moderation Rules with <strong>{terms.helper_role}</strong> access — you
                can approve or decline individual requests and member asks on the{" "}
                {terms.approval_inbox} tab, while auto-rules are managed by a primary{" "}
                {terms.manager_role}.
              </span>
            </div>
          )}

          {previewError && <ErrorBanner message={previewError} onRetry={() => void handlePreviewRules()} />}

          {/* Live Dry-Run Preview Panel */}
          {previewResult && (
            <div className="border-primary/35 bg-primary/5 space-y-3 rounded-xl border p-4">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="info">
                      <Sparkles className="h-3 w-3" />
                      Dry-Run Preview
                    </Badge>
                    <span className="text-xs font-semibold">
                      No requests were modified — showing live TMDB metadata evaluation
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 text-xs tabular-nums">
                    <Badge variant="outline">
                      {previewMatches.length} pending checked
                    </Badge>
                    <Badge variant="success">{previewApproveCount} would approve</Badge>
                    <Badge variant="dangerSoft">{previewDeclineCount} would decline</Badge>
                    <Badge variant="secondary">{previewManualCount} manual</Badge>
                  </div>
                </div>
                <div className="flex items-center gap-1.5">
                  <Button
                    size="xs"
                    variant="outline"
                    disabled={previewingRules}
                    onClick={() => void handlePreviewRules()}
                  >
                    <RefreshCw className={`h-3 w-3 ${previewingRules ? "animate-spin" : ""}`} />
                    Refresh
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    aria-label="Close dry-run preview"
                    onClick={() => setPreviewResult(null)}
                  >
                    <X className="h-3.5 w-3.5" />
                    Close
                  </Button>
                </div>
              </div>

              {previewHasDraftMatches && (
                <div className="border-warning/30 bg-warning/10 text-warning-label rounded-lg border px-3 py-2 text-[0.72rem]">
                  Matches marked <strong>Draft</strong> come from disabled rules so you can verify
                  their filters before enabling them. Disabled rules are skipped during live runs.
                </div>
              )}

              {previewMatches.length === 0 ? (
                <div className="border-border/70 bg-background/60 text-muted-foreground rounded-lg border px-4 py-5 text-center text-xs">
                  No pending requests in <strong>{bin.name}</strong> right now to evaluate.
                </div>
              ) : (
                <div className="space-y-2">
                  {previewMatches.map((match) => {
                    const act = (match.action || "manual").toLowerCase();
                    const isApprove = act === "approve";
                    const isDecline = act === "decline";
                    const ruleName = match.matched_rule_name;
                    const isDraft =
                      Boolean(match.matched_rule_id) && match.matched_rule_enabled === false;
                    const metaSummary = buildPreviewMetadataSummary(match);
                    const reasons = getPreviewReasons(match);

                    return (
                      <div
                        key={match.request_id}
                        className={cn(
                          "bg-background/80 flex flex-col gap-2 rounded-lg border px-3.5 py-3 sm:flex-row sm:items-start sm:justify-between",
                          isApprove
                            ? "border-success/35"
                            : isDecline
                              ? "border-destructive/35"
                              : "border-border/70",
                        )}
                      >
                        <div className="min-w-0 space-y-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="text-sm font-semibold">{match.title}</span>
                            {match.year ? (
                              <span className="text-muted-foreground text-xs tabular-nums">
                                ({match.year})
                              </span>
                            ) : null}
                            {match.media_type && (
                              <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem] capitalize">
                                {match.media_type}
                              </Badge>
                            )}
                            <span className="text-muted-foreground text-xs">
                              by <strong className="text-foreground">{match.requester_username}</strong>
                            </span>
                          </div>

                          {metaSummary ? (
                            <div className="text-muted-foreground text-xs">{metaSummary}</div>
                          ) : (
                            <div className="text-muted-foreground text-[0.7rem] italic">
                              No TMDB metadata summary available
                            </div>
                          )}

                          {reasons.length > 0 && (
                            <div className="flex flex-wrap gap-1 pt-0.5">
                              {reasons.map((r, i) => (
                                <span
                                  key={`${match.request_id}-reason-${i}`}
                                  className="border-border/80 bg-secondary/70 text-foreground/90 rounded-md border px-1.5 py-0.5 text-[0.68rem]"
                                >
                                  {r}
                                </span>
                              ))}
                            </div>
                          )}
                        </div>

                        <div className="flex shrink-0 flex-col items-start gap-1 sm:items-end">
                          {isApprove ? (
                            <Badge variant="success">
                              <CheckCircle2 className="h-3 w-3" />
                              Would Approve
                            </Badge>
                          ) : isDecline ? (
                            <Badge variant="dangerSoft">
                              <XCircle className="h-3 w-3" />
                              Would Decline
                            </Badge>
                          ) : (
                            <Badge variant="secondary">Manual</Badge>
                          )}

                          {ruleName && (
                            <div className="flex flex-wrap items-center gap-1 text-[0.7rem]">
                              <span className="text-muted-foreground">Rule:</span>
                              <span className="font-medium">{ruleName}</span>
                              {isDraft && (
                                <Badge
                                  variant="warning"
                                  className="px-1.5 py-0 text-[0.625rem]"
                                >
                                  Draft
                                </Badge>
                              )}
                            </div>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {sortedRules.length === 0 ? (
            <EmptyPanel
              icon={Bot}
              title="No auto-moderation rules configured"
              description="Add a rule to automatically approve favorite actors or all-ages titles, or decline older, low-rated, or restricted requests without manual triage."
              action={
                canManageAutoRules ? (
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() => {
                      setEditingRule(null);
                      setRuleDialogOpen(true);
                    }}
                  >
                    <Plus className="h-4 w-4" />
                    Add Auto-Rule
                  </Button>
                ) : undefined
              }
            />
          ) : (
            <div className="space-y-3">
              {sortedRules.map((rule, idx) => {
                const isApprove = rule.action === "approve";
                const isBusy = busyRuleId === rule.id || reordering;
                const conditionPills = buildRuleConditionPills(rule);

                return (
                  <div
                    key={rule.id}
                    className={cn(
                      "flex flex-col gap-3 rounded-xl border p-4 transition-colors sm:flex-row sm:items-start sm:justify-between",
                      rule.enabled
                        ? "border-border bg-surface/60"
                        : "border-border/60 bg-background/40 opacity-75",
                    )}
                  >
                    <div className="flex min-w-0 items-start gap-3">
                      <Switch
                        id={`rule-en-${rule.id}`}
                        checked={rule.enabled}
                        disabled={!canManageAutoRules || isBusy}
                        onCheckedChange={(checked) => void handleToggleRuleEnabled(rule, checked)}
                        className="mt-0.5 shrink-0"
                        aria-label={`Enable ${rule.name}`}
                      />
                      <div className="min-w-0 space-y-2">
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge
                            variant="outline"
                            className="bg-secondary/60 px-1.5 font-mono text-[0.7rem] font-semibold tabular-nums"
                            title={`Evaluation order #${idx + 1} (priority value ${rule.priority ?? idx + 1})`}
                          >
                            #{idx + 1}
                          </Badge>
                          <Label
                            htmlFor={`rule-en-${rule.id}`}
                            className="cursor-pointer text-sm font-semibold"
                          >
                            {rule.name}
                          </Label>
                          {!rule.enabled && (
                            <Badge variant="warning" className="text-[0.65rem]">
                              Draft
                            </Badge>
                          )}
                          <Badge variant={isApprove ? "success" : "dangerSoft"}>
                            {isApprove ? (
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
                          <Badge variant="outline">{scopeLabel(rule)}</Badge>
                          <Badge variant="secondary">{mediaTypeLabel(rule.media_type)}</Badge>
                          {isApprove && (
                            <Badge variant="info" className="tabular-nums">
                              {rule.max_per_week > 0
                                ? `Max ${rule.max_per_week}/week`
                                : "Unlimited/week"}
                            </Badge>
                          )}
                          <Badge variant="outline" className="tabular-nums">
                            {rule.match_count ?? 0} matched
                          </Badge>
                        </div>

                        {/* Metadata Condition Pills */}
                        {conditionPills.length > 0 && (
                          <div className="flex flex-wrap items-center gap-1.5">
                            <SlidersHorizontal className="text-muted-foreground h-3 w-3 shrink-0" />
                            {conditionPills.map((pill) => (
                              <span
                                key={pill.key}
                                className={cn(
                                  "inline-flex items-center rounded-md border px-2 py-0.5 text-[0.7rem] font-medium",
                                  pill.tone === "include"
                                    ? "border-primary/30 bg-primary/10 text-primary"
                                    : pill.tone === "exclude"
                                      ? "border-destructive/30 bg-destructive/10 text-destructive-label"
                                      : "border-border/80 bg-background/70 text-foreground/90",
                                )}
                              >
                                {pill.label}
                              </span>
                            ))}
                          </div>
                        )}

                        {!isApprove && rule.decline_reason && (
                          <p className="text-muted-foreground line-clamp-1 text-xs italic">
                            Decline note: &ldquo;{rule.decline_reason}&rdquo;
                          </p>
                        )}
                        {rule.last_matched_at && (
                          <div
                            className="text-muted-foreground text-[0.7rem] tabular-nums"
                            title={formatDateTime(rule.last_matched_at)}
                          >
                            Last matched {formatRelativeTime(rule.last_matched_at)}
                          </div>
                        )}
                      </div>
                    </div>

                    {canManageAutoRules && (
                      <div className="flex shrink-0 items-center gap-1.5">
                        {sortedRules.length > 1 && (
                          <div className="border-border/80 bg-background/60 inline-flex items-center rounded-lg border p-0.5">
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              disabled={isBusy || idx === 0}
                              aria-label={`Move ${rule.name} up`}
                              title="Move priority up (runs earlier)"
                              onClick={() => void handleMoveRule(idx, -1)}
                            >
                              <ArrowUp className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              disabled={isBusy || idx === sortedRules.length - 1}
                              aria-label={`Move ${rule.name} down`}
                              title="Move priority down (runs later)"
                              onClick={() => void handleMoveRule(idx, 1)}
                            >
                              <ArrowDown className="h-3.5 w-3.5" />
                            </Button>
                          </div>
                        )}
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={isBusy}
                          onClick={() => {
                            setEditingRule(rule);
                            setRuleDialogOpen(true);
                          }}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                          Edit
                        </Button>
                        <Button
                          size="icon-sm"
                          variant="outline"
                          disabled={isBusy}
                          aria-label={`Delete ${rule.name}`}
                          className="text-destructive hover:text-destructive"
                          onClick={() => setDeletingRule(rule)}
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
        </div>
      )}

      {/* Decline Reason Dialog */}
      <Dialog open={declineTarget !== null} onOpenChange={(open) => !open && setDeclineTarget(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Decline &ldquo;{declineTarget?.title}&rdquo;?</DialogTitle>
            <DialogDescription>
              Optionally include a short note explaining why this request from{" "}
              <strong>{declineTarget?.requester_username}</strong> was declined.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={handleDeclineSubmit} className="space-y-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="decline-reason">Reason (optional)</Label>
              <Input
                id="decline-reason"
                value={declineReason}
                onChange={(e) => setDeclineReason(e.target.value)}
                placeholder="e.g. Already available under another title"
              />
            </div>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setDeclineTarget(null)}>
                Cancel
              </Button>
              <Button type="submit" variant="destructive" disabled={declineBusy}>
                {declineBusy ? "Declining..." : "Decline Request"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <RequestAutoRuleDialog
        open={ruleDialogOpen}
        onOpenChange={setRuleDialogOpen}
        overview={overview}
        editing={editingRule}
        nextPriority={nextPriority}
        onSaved={async () => {
          setPreviewResult(null);
          await load();
        }}
      />

      <ConfirmActionDialog
        open={deletingRule !== null}
        onOpenChange={(open) => !open && setDeletingRule(null)}
        title={`Delete auto-rule "${deletingRule?.name ?? ""}"?`}
        description="This permanently deletes this auto-moderation rule. Previously approved or declined requests are unaffected."
        confirmLabel="Delete Rule"
        busy={deleteRuleBusy}
        onConfirm={handleConfirmDeleteRule}
      />
    </div>
  );
}
