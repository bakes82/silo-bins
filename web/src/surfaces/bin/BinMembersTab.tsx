import {
  CalendarPlus,
  Clock,
  KeyRound,
  Layers,
  MonitorSmartphone,
  Pencil,
  Plus,
  QrCode,
  RefreshCw,
  Search,
  Shield,
  ShieldCheck,
  Sparkles,
  StickyNote,
  Timer,
  Trash2,
  UserCheck,
  UserPlus,
  Users,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { PageHeader } from "@/components/page/PageHeader";
import { ConfirmActionDialog, EmptyPanel } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { SegmentedTabs, type SegmentedTabItem } from "@/components/ui/segmented-tabs";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  formatDateTime,
  formatEvictionPolicy,
  formatExpiryRelative,
  formatLimit,
  formatQuality,
} from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import { FamilySetupPanel } from "@/surfaces/bin/FamilySetupPanel";
import { GuestPassDialog } from "@/surfaces/bin/GuestPassDialog";
import { MemberDialog } from "@/surfaces/bin/MemberDialog";
import { MemberProfilesDialog } from "@/surfaces/bin/MemberProfilesDialog";
import { MemberSessionsDialog } from "@/surfaces/bin/MemberSessionsDialog";
import { BinDevicesPanel } from "@/surfaces/bin/BinDevicesPanel";
import { SubBinDialog } from "@/surfaces/bin/SubBinDialog";
import { TimedPassDialog } from "@/surfaces/bin/TimedPassDialog";
import type { AccessGroup, ManagerRole, BinMemberView, BinOverview } from "@/types";

interface BinMembersTabProps {
  overview: BinOverview;
  isAdmin: boolean;
  viewerUserId: number;
  refreshing: boolean;
  onRefresh: () => Promise<void> | void;
}

const DORMANT_PRESETS: ReadonlyArray<{ days: number; label: string }> = [
  { days: 0, label: "Off" },
  { days: 30, label: "30 Days" },
  { days: 60, label: "60 Days" },
  { days: 90, label: "90 Days" },
];

type MembersSubTab = "members" | "subbins" | "team" | "devices";

export function BinMembersTab({
  overview,
  isAdmin,
  viewerUserId,
  refreshing,
  onRefresh,
}: BinMembersTabProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canSubgroups = hasCap("subgroups");
  const canInvitations = hasCap("invitations");
  const canProfiles = hasCap("profiles");
  const { bin, parent_group: parent } = overview;
  const subGroups = overview.sub_groups ?? [];
  const members = overview.members ?? [];
  const readOnly = overview.read_only_profile;
  const isHelper = overview.viewer_role === "helper";
  const canManageStructure = !readOnly && !isHelper;
  const canManageSubBins = canManageStructure && (isAdmin || bin.allow_sub_bins);

  const [activeTab, setActiveTab] = useState<MembersSubTab>("members");
  const [memberSearch, setMemberSearch] = useState("");
  const [updatingRoleUserId, setUpdatingRoleUserId] = useState<number | null>(null);
  const [addManagerUserId, setAddManagerUserId] = useState<string>("");
  const [addManagerRole, setAddManagerRole] = useState<ManagerRole>("helper");
  const [addingManager, setAddingManager] = useState(false);

  // Subgroup dialogs
  const [subBinDialogOpen, setSubBinDialogOpen] = useState(false);
  const [editingSubBin, setEditingSubBin] = useState<AccessGroup | null>(null);
  const [deletingSubBin, setDeletingSubBin] = useState<AccessGroup | null>(null);
  const [deleteSubBinBusy, setDeleteSubBinBusy] = useState(false);

  // Member dialogs
  const [memberDialogOpen, setMemberDialogOpen] = useState(false);
  const [editingMember, setEditingMember] = useState<BinMemberView | null>(null);
  const [profilesMember, setProfilesMember] = useState<BinMemberView | null>(null);
  const [sessionsMember, setSessionsMember] = useState<BinMemberView | null>(null);
  const [deletingMember, setDeletingMember] = useState<BinMemberView | null>(null);
  const [deleteMemberBusy, setDeleteMemberBusy] = useState(false);

  // Guest Pass & Timed Pass dialogs
  const [guestPassOpen, setGuestPassOpen] = useState(false);
  const [timedPassMember, setTimedPassMember] = useState<BinMemberView | null>(null);

  // Dormant cleanup policy & 1-click guest extension
  const savedDormantDays = bin.dormant_auto_disable_days ?? 0;
  const [dormantDays, setDormantDays] = useState<number>(savedDormantDays);
  const [savingPolicy, setSavingPolicy] = useState(false);
  const [sweeping, setSweeping] = useState(false);
  const [extendingMemberId, setExtendingMemberId] = useState<string | null>(null);

  useEffect(() => {
    setDormantDays(bin.dormant_auto_disable_days ?? 0);
  }, [bin.id, bin.dormant_auto_disable_days]);

  const memberCountByGroup = useMemo(() => {
    const counts = new Map<string, number>();
    for (const m of members) {
      const gid = m.access_group_id || parent.id;
      counts.set(gid, (counts.get(gid) ?? 0) + 1);
    }
    return counts;
  }, [members, parent.id]);

  const managerEntries = useMemo(() => {
    const byId = new Map<
      number,
      {
        userId: number;
        username: string;
        email?: string;
        subGroupName?: string;
        role: ManagerRole;
      }
    >();

    const resolveRole = (uid: number, memberRole?: ManagerRole | ""): ManagerRole => {
      if (memberRole === "helper") return "helper";
      if (memberRole === "manager") return "manager";
      const mapRole = bin.manager_roles?.[String(uid)];
      return mapRole === "helper" ? "helper" : "manager";
    };

    for (const m of members) {
      if (!m.is_manager) continue;
      const uid = Number(m.id);
      if (!Number.isFinite(uid) || uid <= 0) continue;
      byId.set(uid, {
        userId: uid,
        username: m.username,
        email: m.email || undefined,
        subGroupName: m.sub_group_name || parent.name,
        role: resolveRole(uid, m.manager_role),
      });
    }

    for (const uid of bin.manager_user_ids ?? []) {
      if (!Number.isFinite(uid) || uid <= 0 || byId.has(uid)) continue;
      const matched = members.find((m) => Number(m.id) === uid);
      byId.set(uid, {
        userId: uid,
        username: matched?.username || `User #${uid}`,
        email: matched?.email || undefined,
        subGroupName: matched?.sub_group_name || undefined,
        role: resolveRole(uid, matched?.manager_role),
      });
    }

    return Array.from(byId.values()).sort((a, b) => {
      if (a.role !== b.role) return a.role === "manager" ? -1 : 1;
      return a.username.localeCompare(b.username);
    });
  }, [members, bin.manager_user_ids, bin.manager_roles, parent.name]);

  const fullManagerCount = useMemo(
    () => managerEntries.filter((entry) => entry.role === "manager").length,
    [managerEntries],
  );

  const assignableMembers = useMemo(() => {
    const assigned = new Set(managerEntries.map((entry) => entry.userId));
    return members
      .filter((m) => {
        const uid = Number(m.id);
        return Number.isFinite(uid) && uid > 0 && !assigned.has(uid);
      })
      .sort((a, b) => a.username.localeCompare(b.username));
  }, [members, managerEntries]);

  async function handleAddBinManager() {
    const uid = Number(addManagerUserId);
    if (!Number.isFinite(uid) || uid <= 0) return;
    const target = assignableMembers.find((m) => Number(m.id) === uid);
    setAddingManager(true);
    try {
      await api.addBinManager(bin.id, uid, addManagerRole);
      toast.success(
        `Added ${target?.username ?? `user #${uid}`} as ${addManagerRole === "helper" ? terms.helper_role : terms.manager_role}.`,
      );
      setAddManagerUserId("");
      await onRefresh();
    } catch (err) {
      toast.error(
        getErrorMessage(err, `Failed to assign ${terms.manager_role} / ${terms.helper_role}.`),
      );
    } finally {
      setAddingManager(false);
    }
  }

  async function handleRemoveBinManager(userId: number, username: string, role: ManagerRole) {
    setUpdatingRoleUserId(userId);
    try {
      await api.removeBinManager(bin.id, userId);
      toast.success(
        `Removed ${username} as ${role === "helper" ? terms.helper_role : terms.manager_role}.`,
      );
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to remove ${username}.`));
    } finally {
      setUpdatingRoleUserId(null);
    }
  }

  async function handleManagerRoleChange(
    userId: number,
    username: string,
    nextRole: ManagerRole,
  ) {
    setUpdatingRoleUserId(userId);
    try {
      await api.updateBinManagerRole(bin.id, userId, nextRole);
      toast.success(
        `Updated ${username} to ${nextRole === "helper" ? terms.helper_role : terms.manager_role}.`,
      );
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to update role for ${username}.`));
    } finally {
      setUpdatingRoleUserId(null);
    }
  }

  const filteredMembers = useMemo(() => {
    const q = memberSearch.trim().toLowerCase();
    if (!q) return members;
    return members.filter(
      (m) =>
        m.username.toLowerCase().includes(q) ||
        (m.email && m.email.toLowerCase().includes(q)) ||
        (m.member_note && m.member_note.toLowerCase().includes(q)) ||
        m.sub_group_name.toLowerCase().includes(q),
    );
  }, [members, memberSearch]);

  async function handleConfirmDeleteSubBin() {
    if (!deletingSubBin) return;
    setDeleteSubBinBusy(true);
    try {
      await api.deleteSubBin(bin.id, deletingSubBin.id);
      toast.success(`Deleted ${terms.subgroup_singular} "${deletingSubBin.name}".`);
      setDeletingSubBin(null);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to delete ${terms.subgroup_singular}.`));
    } finally {
      setDeleteSubBinBusy(false);
    }
  }

  async function handleConfirmDeleteMember() {
    if (!deletingMember) return;
    setDeleteMemberBusy(true);
    try {
      await api.deleteMember(bin.id, deletingMember.id);
      toast.success(`Deleted member "${deletingMember.username}".`);
      setDeletingMember(null);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to delete member."));
    } finally {
      setDeleteMemberBusy(false);
    }
  }

  async function handleSaveDormantPolicy() {
    setSavingPolicy(true);
    try {
      const res = await api.updateBinLifecyclePolicy(bin.id, {
        dormant_auto_disable_days: dormantDays,
      });
      const resolvedDays = res.dormant_auto_disable_days;
      toast.success(
        resolvedDays > 0
          ? `Dormant cleanup set to auto-disable after ${resolvedDays} days of inactivity.`
          : "Disabled automatic dormant member cleanup.",
      );
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update dormant cleanup policy."));
    } finally {
      setSavingPolicy(false);
    }
  }

  async function handleSweepLifecycle() {
    setSweeping(true);
    try {
      const res = await api.sweepBinLifecycle(bin.id);
      if (res.swept_expired === 0 && res.swept_dormant === 0) {
        toast.info("Cleanup check complete — no expired or dormant accounts needed action.");
      } else {
        const parts: string[] = [];
        if (res.swept_expired > 0) {
          parts.push(`${res.swept_expired} expired`);
        }
        if (res.swept_dormant > 0) {
          parts.push(`${res.swept_dormant} dormant`);
        }
        toast.success(`Cleanup complete: ${parts.join(", ")} account(s) processed.`);
      }
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to run lifecycle cleanup check."));
    } finally {
      setSweeping(false);
    }
  }

  async function handleExtendGuestPass(member: BinMemberView) {
    setExtendingMemberId(member.id);
    try {
      await api.updateMemberLifecycle(bin.id, member.id, { extend_days: 7 });
      toast.success(`Extended guest pass for "${member.username}" by 7 days.`);
      await onRefresh();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to extend guest pass."));
    } finally {
      setExtendingMemberId(null);
    }
  }

  const seatsFull = bin.max_accounts > 0 && members.length >= bin.max_accounts;

  const memberTabs: ReadonlyArray<SegmentedTabItem<MembersSubTab>> = useMemo(() => {
    const items: SegmentedTabItem<MembersSubTab>[] = [
      { value: "members", label: "Members", icon: Users, badge: members.length },
    ];
    if (canSubgroups) {
      items.push({
        value: "subbins",
        label: terms.subgroup_plural,
        icon: Layers,
        badge: subGroups.length,
      });
    }
    items.push(
      {
        value: "team",
        label: `${terms.manager_role} & ${terms.helper_role}s`,
        icon: Shield,
        badge: managerEntries.length,
      },
      { value: "devices", label: "Devices", icon: MonitorSmartphone },
    );
    return items;
  }, [
    canSubgroups,
    members.length,
    subGroups.length,
    managerEntries.length,
    terms.subgroup_plural,
    terms.manager_role,
    terms.helper_role,
  ]);

  useEffect(() => {
    if (!canSubgroups && activeTab === "subbins") {
      setActiveTab("members");
    }
  }, [canSubgroups, activeTab]);

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{bin.name}</Badge>
            <Badge variant="outline" className="tabular-nums">
              {members.length} / {formatLimit(bin.max_accounts)} seats
            </Badge>
          </div>
        }
        title={`Members & ${terms.subgroup_plural}`}
        subtitle={`Manage ${terms.group_singular} members, nested ${terms.subgroup_plural}, ${terms.manager_role} & ${terms.helper_role} roles, and friendly device names.`}
        actions={
          <>
            <Button variant="outline" onClick={() => void onRefresh()} disabled={refreshing}>
              <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
              Refresh
            </Button>
            {canManageStructure && (
              <>
                {canInvitations && (
                  <Button
                    variant="secondary"
                    disabled={seatsFull}
                    onClick={() => setGuestPassOpen(true)}
                  >
                    <QrCode className="h-4 w-4" />
                    QR {terms.guest_pass}
                  </Button>
                )}
                <Button
                  disabled={seatsFull}
                  onClick={() => {
                    setEditingMember(null);
                    setMemberDialogOpen(true);
                  }}
                >
                  <UserPlus className="h-4 w-4" />
                  Add Member
                </Button>
              </>
            )}
          </>
        }
      />

      {/* HH-13: Guided Family Setup & Resumable Household Checklist */}
      <FamilySetupPanel
        overview={overview}
        canManageStructure={canManageStructure}
        onAddSeparateAccount={() => {
          setEditingMember(null);
          setMemberDialogOpen(true);
        }}
        onAddChildProfile={(member) => {
          setProfilesMember(member);
        }}
        onAddTemporaryGuest={() => {
          setGuestPassOpen(true);
        }}
        onRefreshOverview={onRefresh}
      />

      <SegmentedTabs
        size="sm"
        items={memberTabs}
        value={activeTab}
        onValueChange={setActiveTab}
        ariaLabel={`Members, ${terms.subgroup_plural}, ${terms.manager_role}s & ${terms.helper_role}s, and Devices`}
      />

      {/* TAB: Members (Table + Dormant Policy Bar) */}
      {activeTab === "members" && (
        <div className="space-y-6">
          <Card>
            <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <CardTitle className="flex items-center gap-2">
                  <Users className="text-muted-foreground h-4 w-4" />
                  {terms.group_singular} Members
                  <Badge variant="secondary" className="tabular-nums">
                    {members.length} / {formatLimit(bin.max_accounts)} seats
                  </Badge>
                </CardTitle>
                <CardDescription>
                  Accounts inside <strong>{parent.name}</strong> and its {terms.subgroup_plural}.
                </CardDescription>
              </div>
              <div className="relative w-full sm:w-64">
                <Search className="text-muted-foreground pointer-events-none absolute start-3 top-1/2 h-4 w-4 -translate-y-1/2" />
                <Input
                  value={memberSearch}
                  onChange={(e) => setMemberSearch(e.target.value)}
                  placeholder="Search name, group, or note..."
                  className="ps-9"
                />
              </div>
            </CardHeader>
            <CardContent>
              {filteredMembers.length === 0 ? (
                <EmptyPanel
                  icon={Users}
                  title={members.length === 0 ? "No members in this Bin yet" : "No matching members"}
                  description={
                    members.length === 0
                      ? "Add a Bin member directly or send an invitation link from the Invites tab."
                      : "Try clearing your search query."
                  }
                />
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>Member</TableHead>
                      <TableHead>Group / {terms.subgroup_singular}</TableHead>
                      <TableHead>Streams / Tx</TableHead>
                      <TableHead>VIP Priority</TableHead>
                      <TableHead>Quality &amp; Permissions</TableHead>
                      <TableHead className="text-end">Actions</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filteredMembers.map((m) => {
                      const uid = Number(m.id);
                      const canDelete =
                        canManageStructure && uid !== viewerUserId && (isAdmin || !m.is_manager);
                      const memberManagerRole: ManagerRole =
                        m.manager_role === "helper" || bin.manager_roles?.[String(uid)] === "helper"
                          ? "helper"
                          : "manager";
                      return (
                        <TableRow key={m.id}>
                          <TableCell>
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="font-semibold">{m.username}</span>
                              {m.is_manager &&
                                (memberManagerRole === "helper" ? (
                                  <Badge variant="secondary">
                                    <ShieldCheck className="h-3 w-3" />
                                    {terms.helper_role}
                                  </Badge>
                                ) : (
                                  <Badge variant="info">
                                    <Shield className="h-3 w-3" />
                                    {terms.manager_role}
                                  </Badge>
                                ))}
                              {!m.enabled && <Badge variant="dangerSoft">Disabled</Badge>}
                              {m.is_expired ? (
                                <Badge
                                  variant="dangerSoft"
                                  title={m.expires_at ? formatDateTime(m.expires_at) : undefined}
                                >
                                  Expired
                                </Badge>
                              ) : m.expires_at ? (
                                <Badge variant="warning" title={formatDateTime(m.expires_at)}>
                                  <Clock className="h-3 w-3" />
                                  Guest account · expires {formatExpiryRelative(m.expires_at)}
                                </Badge>
                              ) : null}
                              {m.is_dormant && (
                                <Badge variant="warning">
                                  Dormant
                                  {typeof m.inactive_days === "number" && m.inactive_days > 0
                                    ? ` (${m.inactive_days}d)`
                                    : ""}
                                </Badge>
                              )}
                            </div>
                            {m.email && (
                              <div className="text-muted-foreground text-xs">{m.email}</div>
                            )}
                            {m.member_note && (
                              <div
                                className="text-muted-foreground mt-0.5 flex items-center gap-1 text-[0.7rem] italic"
                                title={m.member_note}
                              >
                                <StickyNote className="h-3 w-3 shrink-0 not-italic opacity-70" />
                                <span className="max-w-[240px] truncate">{m.member_note}</span>
                              </div>
                            )}
                          </TableCell>
                          <TableCell>
                            <Badge variant={m.is_sub_group ? "secondary" : "outline"}>
                              {m.sub_group_name || parent.name}
                            </Badge>
                          </TableCell>
                          <TableCell className="whitespace-nowrap text-xs tabular-nums">
                            <div className="font-medium">
                              {formatLimit(m.effective_policy.max_streams, "str")}
                            </div>
                            <div className="text-muted-foreground">
                              {m.effective_policy.transcode_allowed
                                ? formatLimit(m.effective_policy.max_transcodes, "tx")
                                : "Direct only"}
                            </div>
                          </TableCell>
                          <TableCell className="whitespace-nowrap">
                            <Badge variant="outline" className="tabular-nums">
                              P{m.effective_policy.stream_priority}
                            </Badge>
                            {m.stream_priority != null && (
                              <span className="text-muted-foreground ms-1.5 text-[0.7rem]">
                                override
                              </span>
                            )}
                          </TableCell>
                          <TableCell>
                            <div className="flex flex-wrap gap-1">
                              <Badge variant="secondary">
                                {formatQuality(m.effective_policy.max_playback_quality)}
                              </Badge>
                              {m.effective_policy.transcode_allowed && (
                                <Badge variant="outline">Transcode</Badge>
                              )}
                              {m.effective_policy.download_allowed && (
                                <Badge variant="outline">Downloads</Badge>
                              )}
                              {m.effective_policy.requests_allowed && (
                                <Badge variant="outline">Requests</Badge>
                              )}
                            </div>
                          </TableCell>
                          <TableCell className="text-end whitespace-nowrap">
                            <div className="flex items-center justify-end gap-1.5">
                              {canManageStructure && m.expires_at && (
                                <Button
                                  size="sm"
                                  variant="outline"
                                  disabled={extendingMemberId === m.id}
                                  title="Extend guest pass by 7 days & re-enable"
                                  onClick={() => void handleExtendGuestPass(m)}
                                >
                                  <CalendarPlus className="h-3.5 w-3.5" />
                                  {extendingMemberId === m.id ? "..." : "+7d"}
                                </Button>
                              )}
                              {canProfiles && (
                                <Button
                                  size="sm"
                                  variant="outline"
                                  onClick={() => setProfilesMember(m)}
                                >
                                  <KeyRound className="h-3.5 w-3.5" />
                                  {isHelper ? "View Profiles" : "Profiles & PIN"}
                                </Button>
                              )}
                              {!readOnly && m.role !== "admin" && !m.is_owner && (
                                <Button
                                  size="icon-sm"
                                  variant="outline"
                                  title={`Grant Timed Pass to ${m.username}`}
                                  aria-label={`Grant timed pass to ${m.username}`}
                                  onClick={() => setTimedPassMember(m)}
                                >
                                  <Timer className="h-3.5 w-3.5" />
                                </Button>
                              )}
                              <Button
                                size="icon-sm"
                                variant="outline"
                                title={isHelper ? "View Login Sessions" : "Devices & Sign Out"}
                                aria-label={`Devices and sessions for ${m.username}`}
                                onClick={() => setSessionsMember(m)}
                              >
                                <MonitorSmartphone className="h-3.5 w-3.5" />
                              </Button>
                              {canManageStructure && (
                                <Button
                                  size="icon-sm"
                                  variant="outline"
                                  aria-label={`Edit ${m.username}`}
                                  onClick={() => {
                                    setEditingMember(m);
                                    setMemberDialogOpen(true);
                                  }}
                                >
                                  <Pencil className="h-3.5 w-3.5" />
                                </Button>
                              )}
                              {canDelete && (
                                <Button
                                  size="icon-sm"
                                  variant="outline"
                                  aria-label={`Delete ${m.username}`}
                                  className="text-destructive hover:text-destructive"
                                  onClick={() => setDeletingMember(m)}
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </Button>
                              )}
                            </div>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>

          {/* Dormant Auto-Disable Policy Bar */}
          <Card className="py-4">
            <CardContent className="flex flex-col gap-3.5 lg:flex-row lg:items-center lg:justify-between">
              <div className="flex items-start gap-3">
                <div className="bg-secondary/80 border-border/70 text-muted-foreground mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border">
                  <UserCheck className="h-4 w-4" />
                </div>
                <div className="space-y-0.5">
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="text-sm font-semibold">Dormant Account Cleanup</h3>
                    <Badge variant={savedDormantDays > 0 ? "info" : "outline"}>
                      {savedDormantDays > 0 ? `Auto-disable after ${savedDormantDays}d` : "Off"}
                    </Badge>
                  </div>
                  <p className="text-muted-foreground text-xs leading-relaxed">
                    Automatically disable inactive members and enforce guest account expiration
                    dates. {terms.manager_role}s are always exempt.
                  </p>
                </div>
              </div>

              {canManageStructure && (
                <div className="flex flex-wrap items-center gap-2">
                  <div
                    role="group"
                    aria-label="Auto-Disable Inactive Members"
                    className="border-border/80 bg-surface/75 inline-flex items-center gap-0.5 rounded-xl border p-1"
                  >
                    {DORMANT_PRESETS.map((opt) => {
                      const active = dormantDays === opt.days;
                      return (
                        <button
                          key={opt.days}
                          type="button"
                          aria-pressed={active}
                          onClick={() => setDormantDays(opt.days)}
                          className={cn(
                            "rounded-lg px-2.5 py-1 text-xs font-medium transition-all",
                            active
                              ? "bg-card text-foreground ring-border/70 shadow-xs ring-1"
                              : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
                          )}
                        >
                          {opt.label}
                        </button>
                      );
                    })}
                  </div>
                  <Button
                    size="sm"
                    disabled={savingPolicy || dormantDays === savedDormantDays}
                    onClick={() => void handleSaveDormantPolicy()}
                  >
                    {savingPolicy ? "Saving..." : "Save"}
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={sweeping}
                    onClick={() => void handleSweepLifecycle()}
                  >
                    <Sparkles className="h-3.5 w-3.5" />
                    {sweeping ? "Checking..." : "Check Now"}
                  </Button>
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      )}

      {/* TAB: Nested Subgroups */}
      {activeTab === "subbins" && (
        <Card>
          <CardHeader className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div className="space-y-1">
              <CardTitle className="flex items-center gap-2">
                <Layers className="text-muted-foreground h-4 w-4" />
                Nested {terms.subgroup_plural}
              </CardTitle>
              <CardDescription>
                Nested Access Groups under <strong>{parent.name}</strong> (Ceiling:{" "}
                {formatLimit(parent.group_max_streams, "streams")} ·{" "}
                {formatLimit(parent.group_max_transcodes, "transcodes")} ·{" "}
                {formatQuality(parent.max_playback_quality)}).
              </CardDescription>
            </div>
            {canManageSubBins && (
              <Button
                size="sm"
                onClick={() => {
                  setEditingSubBin(null);
                  setSubBinDialogOpen(true);
                }}
              >
                <Plus className="h-4 w-4" />
                New {terms.subgroup_singular}
              </Button>
            )}
          </CardHeader>
          <CardContent>
            {!bin.allow_sub_bins && !isAdmin ? (
              <EmptyPanel
                icon={Layers}
                title={`${terms.subgroup_plural} are disabled for this ${terms.group_singular}`}
                description={`Your server administrator has disabled nested ${terms.subgroup_plural} for this ${terms.group_singular}. All members inherit the parent ${terms.group_singular} group.`}
              />
            ) : subGroups.length === 0 ? (
              <EmptyPanel
                icon={Layers}
                title={`No ${terms.subgroup_plural} yet`}
                description={`Create ${terms.subgroup_plural} like Guests, Standard, or VIP Tiers to carve out stricter stream caps, quality ceilings, or priority levels.`}
                action={
                  canManageSubBins ? (
                    <Button
                      size="sm"
                      onClick={() => {
                        setEditingSubBin(null);
                        setSubBinDialogOpen(true);
                      }}
                    >
                      <Plus className="h-4 w-4" />
                      New {terms.subgroup_singular}
                    </Button>
                  ) : undefined
                }
              />
            ) : (
              <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
                {subGroups.map((sg) => {
                  const count = memberCountByGroup.get(sg.id) ?? 0;
                  return (
                    <div
                      key={sg.id}
                      className="border-border bg-surface/60 flex flex-col justify-between gap-4 rounded-xl border p-4"
                    >
                      <div className="space-y-2.5">
                        <div className="flex items-start justify-between gap-2">
                          <div className="min-w-0">
                            <div className="truncate font-semibold">{sg.name}</div>
                            {sg.description && (
                              <p className="text-muted-foreground mt-0.5 line-clamp-2 text-xs">
                                {sg.description}
                              </p>
                            )}
                          </div>
                          <Badge variant="outline" className="shrink-0 tabular-nums">
                            {count} member{count === 1 ? "" : "s"}
                          </Badge>
                        </div>

                        <div className="grid grid-cols-2 gap-2 text-xs">
                          <div className="bg-background/60 border-border/60 rounded-lg border px-2.5 py-1.5">
                            <div className="text-muted-foreground text-[0.65rem] uppercase">
                              Pool Cap
                            </div>
                            <div className="mt-0.5 font-medium tabular-nums">
                              {formatLimit(sg.group_max_streams, "str")} /{" "}
                              {formatLimit(sg.group_max_transcodes, "tx")}
                            </div>
                          </div>
                          <div className="bg-background/60 border-border/60 rounded-lg border px-2.5 py-1.5">
                            <div className="text-muted-foreground text-[0.65rem] uppercase">
                              Per-Member
                            </div>
                            <div className="mt-0.5 font-medium tabular-nums">
                              {formatLimit(sg.max_streams, "str")} /{" "}
                              {formatLimit(sg.max_transcodes, "tx")}
                            </div>
                          </div>
                        </div>

                        <div className="flex flex-wrap gap-1.5">
                          <Badge variant="info" className="tabular-nums">
                            VIP P{sg.stream_priority}
                          </Badge>
                          <Badge variant="secondary">
                            {formatQuality(sg.max_playback_quality)}
                          </Badge>
                          <Badge variant="outline">
                            {formatEvictionPolicy(sg.group_eviction_policy)}
                          </Badge>
                          {sg.transcode_allowed && <Badge variant="outline">Transcode</Badge>}
                          {sg.download_allowed && <Badge variant="outline">Downloads</Badge>}
                          {sg.requests_allowed && <Badge variant="outline">Requests</Badge>}
                        </div>
                      </div>

                      {canManageSubBins && (
                        <div className="border-border/70 flex items-center justify-end gap-1.5 border-t pt-3">
                          <Button
                            size="sm"
                            variant="outline"
                            onClick={() => {
                              setEditingSubBin(sg);
                              setSubBinDialogOpen(true);
                            }}
                          >
                            <Pencil className="h-3.5 w-3.5" />
                            Edit
                          </Button>
                          <Button
                            size="sm"
                            variant="outline"
                            className="text-destructive hover:text-destructive"
                            onClick={() => setDeletingSubBin(sg)}
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                            Delete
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
      )}

      {/* TAB: Team Roles */}
      {activeTab === "team" && (
        <Card>
          <CardHeader>
            <CardTitle className="flex flex-wrap items-center gap-2">
              <Shield className="text-primary h-4 w-4" />
              {terms.manager_role}s &amp; {terms.helper_role}s
              <Badge variant="secondary" className="tabular-nums">
                {managerEntries.length} assigned
              </Badge>
            </CardTitle>
            <CardDescription>
              {terms.manager_role}s control {terms.group_singular} structure, members,{" "}
              {terms.subgroup_plural}, rules, and webhooks. {terms.helper_role}s handle day-to-day
              moderation: approving requests &amp; asks, pausing/stopping streams, granting bonus
              &amp; {terms.reward.toLowerCase()} minutes, issuing {terms.pass_plural.toLowerCase()},
              and naming devices.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            {canManageStructure && assignableMembers.length > 0 && (
              <div className="border-border bg-surface/60 flex flex-col gap-2.5 rounded-xl border p-3 sm:flex-row sm:items-end">
                <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                  <span className="text-muted-foreground text-xs font-medium">
                    Assign a {terms.group_singular} member
                  </span>
                  <Select
                    value={addManagerUserId}
                    disabled={addingManager}
                    onValueChange={setAddManagerUserId}
                  >
                    <SelectTrigger
                      aria-label={`Select ${terms.group_singular} member to assign`}
                      className="h-9 text-xs"
                    >
                      <SelectValue placeholder={`Choose a ${terms.group_singular} member...`} />
                    </SelectTrigger>
                    <SelectContent>
                      {assignableMembers.map((m) => (
                        <SelectItem key={m.id} value={String(m.id)}>
                          {m.username}
                          {m.sub_group_name ? ` · ${m.sub_group_name}` : ""}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div className="flex flex-col gap-1.5 sm:w-44">
                  <span className="text-muted-foreground text-xs font-medium">Role</span>
                  <Select
                    value={addManagerRole}
                    disabled={addingManager}
                    onValueChange={(val) => setAddManagerRole(val as ManagerRole)}
                  >
                    <SelectTrigger aria-label="Role for new co-manager" className="h-9 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="helper">{terms.helper_role} (Day-to-Day)</SelectItem>
                      <SelectItem value="manager">{terms.manager_role}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
                <Button
                  type="button"
                  size="sm"
                  className="h-9 shrink-0"
                  disabled={addingManager || !addManagerUserId}
                  onClick={() => void handleAddBinManager()}
                >
                  <UserPlus className="h-3.5 w-3.5" />
                  {addingManager ? "Adding..." : "Add Role"}
                </Button>
              </div>
            )}

            {managerEntries.length === 0 ? (
              <EmptyPanel
                icon={Shield}
                title={`No ${terms.manager_role}s assigned`}
                description={`Assign one or more ${terms.manager_role}s above or in Owner Setup to delegate day-to-day management.`}
              />
            ) : (
              <div className="divide-border/70 border-border bg-surface/40 divide-y rounded-xl border">
                {managerEntries.map((entry) => {
                  const isLastFullManager = entry.role === "manager" && fullManagerCount <= 1;
                  const isBusy = updatingRoleUserId === entry.userId;
                  const isSelf = entry.userId === viewerUserId;

                  return (
                    <div
                      key={entry.userId}
                      className="flex flex-col gap-3 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
                    >
                      <div className="min-w-0 space-y-0.5">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-sm font-semibold">{entry.username}</span>
                          {isSelf && (
                            <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                              You
                            </Badge>
                          )}
                          {entry.role === "helper" ? (
                            <Badge variant="secondary">
                              <ShieldCheck className="h-3 w-3" />
                              {terms.helper_role}
                            </Badge>
                          ) : (
                            <Badge variant="info">
                              <Shield className="h-3 w-3" />
                              {terms.manager_role}
                            </Badge>
                          )}
                          {entry.subGroupName && (
                            <span className="text-muted-foreground text-xs">
                              · {entry.subGroupName}
                            </span>
                          )}
                        </div>
                        {entry.email && (
                          <div className="text-muted-foreground text-xs">{entry.email}</div>
                        )}
                      </div>

                      {canManageStructure && (
                        <div className="flex flex-col items-start gap-1 sm:items-end">
                          <div className="flex flex-wrap items-center gap-2">
                            <Select
                              value={entry.role}
                              disabled={isBusy || isLastFullManager}
                              onValueChange={(nextVal) => {
                                const nextRole = nextVal as ManagerRole;
                                if (nextRole !== entry.role) {
                                  void handleManagerRoleChange(
                                    entry.userId,
                                    entry.username,
                                    nextRole,
                                  );
                                }
                              }}
                            >
                              <SelectTrigger
                                aria-label={`Manager role for ${entry.username}`}
                                className="h-8 w-44 text-xs"
                              >
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectItem value="manager">{terms.manager_role}</SelectItem>
                                <SelectItem value="helper" disabled={isLastFullManager}>
                                  {terms.helper_role}
                                </SelectItem>
                              </SelectContent>
                            </Select>
                            <Button
                              type="button"
                              size="xs"
                              variant="ghost"
                              className="text-muted-foreground hover:text-destructive"
                              disabled={isBusy || isLastFullManager}
                              title={
                                isLastFullManager
                                  ? `At least one ${terms.manager_role} is required`
                                  : `Remove ${entry.username} as ${entry.role === "helper" ? terms.helper_role : terms.manager_role}`
                              }
                              onClick={() =>
                                void handleRemoveBinManager(
                                  entry.userId,
                                  entry.username,
                                  entry.role,
                                )
                              }
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                              Remove
                            </Button>
                          </div>
                          {isLastFullManager && (
                            <span className="text-muted-foreground text-[0.68rem]">
                              At least one Full Manager is required
                            </span>
                          )}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {/* TAB: Friendly Device Nicknames & New-Device Alerts */}
      {activeTab === "devices" && (
        <BinDevicesPanel
          binId={bin.id}
          isHelper={isHelper}
          readOnly={readOnly}
          onDevicesChanged={onRefresh}
        />
      )}

      <SubBinDialog
        open={subBinDialogOpen}
        onOpenChange={setSubBinDialogOpen}
        binId={bin.id}
        parentGroup={parent}
        editingSubBin={editingSubBin}
        onSaved={onRefresh}
      />

      <MemberDialog
        open={memberDialogOpen}
        onOpenChange={setMemberDialogOpen}
        binId={bin.id}
        parentGroup={parent}
        subGroups={subGroups}
        editingMember={editingMember}
        onSaved={onRefresh}
      />

      <MemberProfilesDialog
        open={profilesMember !== null}
        onOpenChange={(open) => !open && setProfilesMember(null)}
        binId={bin.id}
        member={profilesMember}
        readOnly={readOnly || isHelper}
      />

      <MemberSessionsDialog
        open={sessionsMember !== null}
        onOpenChange={(open) => !open && setSessionsMember(null)}
        binId={bin.id}
        member={sessionsMember}
        readOnly={readOnly || isHelper}
        canSignOutAll={
          !isHelper &&
          sessionsMember !== null &&
          Number(sessionsMember.id) !== viewerUserId &&
          (isAdmin || !sessionsMember.is_manager)
        }
        onChanged={onRefresh}
      />

      <ConfirmActionDialog
        open={deletingSubBin !== null}
        onOpenChange={(open) => !open && setDeletingSubBin(null)}
        title={`Delete ${terms.subgroup_singular} "${deletingSubBin?.name ?? ""}"?`}
        description={`Members currently assigned to this ${terms.subgroup_singular} will need to be reassigned or moved back to the parent ${terms.group_singular}.`}
        confirmLabel={`Delete ${terms.subgroup_singular}`}
        busy={deleteSubBinBusy}
        onConfirm={handleConfirmDeleteSubBin}
      />

      <ConfirmActionDialog
        open={deletingMember !== null}
        onOpenChange={(open) => !open && setDeletingMember(null)}
        title={`Delete account "${deletingMember?.username ?? ""}"?`}
        description="This permanently deletes the member's Silo account, profiles, and watch history. This cannot be undone."
        confirmLabel="Delete Member"
        busy={deleteMemberBusy}
        onConfirm={handleConfirmDeleteMember}
      />

      <GuestPassDialog
        open={guestPassOpen}
        onOpenChange={setGuestPassOpen}
        overview={overview}
        onCreated={onRefresh}
      />

      <TimedPassDialog
        open={timedPassMember !== null}
        onOpenChange={(open) => !open && setTimedPassMember(null)}
        overview={overview}
        initialMember={timedPassMember}
        onCreated={onRefresh}
      />
    </div>
  );
}
