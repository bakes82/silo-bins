import {
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Circle,
  Copy,
  MailPlus,
  QrCode,
  ShieldCheck,
  Sparkles,
  UserPlus,
  Users,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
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
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  BinMemberView,
  BinOverview,
  BinSetupChecklistView,
  InvitationDelivery,
} from "@/types";

interface FamilySetupPanelProps {
  overview: BinOverview;
  canManageStructure: boolean;
  onAddSeparateAccount: () => void;
  onAddChildProfile: (member: BinMemberView) => void;
  onAddTemporaryGuest: () => void;
  onRefreshOverview: () => Promise<void> | void;
}

export function FamilySetupPanel({
  overview,
  canManageStructure,
  onAddSeparateAccount,
  onAddChildProfile,
  onAddTemporaryGuest,
  onRefreshOverview,
}: FamilySetupPanelProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canInvitations = hasCap("invitations");
  const canProfiles = hasCap("profiles");
  const { bin, parent_group: parent } = overview;
  const members = useMemo(() => overview.members ?? [], [overview.members]);

  const [checklist, setChecklist] = useState<BinSetupChecklistView | null>(null);
  const [collapsed, setCollapsed] = useState(false);
  const [updatingChecklist, setUpdatingChecklist] = useState(false);

  // Invite Adult Helper dialog state
  const [helperDialogOpen, setHelperDialogOpen] = useState(false);
  const [helperEmail, setHelperEmail] = useState("");
  const [helperDelivery, setHelperDelivery] = useState<"link" | "email">("link");
  const [helperNote, setHelperNote] = useState("");
  const [helperCreating, setHelperCreating] = useState(false);
  const [helperDeliveryResult, setHelperDeliveryResult] = useState<InvitationDelivery | null>(null);
  const [copiedLink, setCopiedLink] = useState(false);

  // Child Profile parent-account picker dialog (when >1 adult member exists)
  const [childPickerOpen, setChildPickerOpen] = useState(false);
  const [selectedParentUserId, setSelectedParentUserId] = useState("");

  const loadChecklist = useCallback(async () => {
    try {
      const data = await api.getBinSetupChecklist(bin.id);
      setChecklist(data);
      if (data.dismissed) {
        setCollapsed(true);
      }
    } catch {
      // Best-effort; panel degrades gracefully
    }
  }, [bin.id]);

  useEffect(() => {
    void loadChecklist();
  }, [loadChecklist, overview.bin.revision, members.length]);

  const adultAccounts = useMemo(() => {
    return members
      .filter((m) => m.enabled)
      .sort((a, b) => {
        if (a.is_manager !== b.is_manager) return a.is_manager ? -1 : 1;
        return a.username.localeCompare(b.username);
      });
  }, [members]);

  function handleOpenChildProfileFlow() {
    if (adultAccounts.length === 0) {
      toast.info("Create a member account first, then add shared profiles onto it.");
      onAddSeparateAccount();
      return;
    }
    if (adultAccounts.length === 1) {
      onAddChildProfile(adultAccounts[0]);
      return;
    }
    setSelectedParentUserId(adultAccounts[0].id);
    setChildPickerOpen(true);
  }

  async function handleUpdateChecklist(patch: {
    dismissed?: boolean;
    no_child_routines_needed?: boolean;
    mark_approval_tested?: boolean;
  }) {
    if (!canManageStructure) return;
    setUpdatingChecklist(true);
    try {
      const updated = await api.updateBinSetupChecklist(bin.id, patch);
      setChecklist(updated);
      if (patch.dismissed !== undefined) {
        setCollapsed(patch.dismissed);
      }
      toast.success("Updated Bin setup checklist.");
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update setup checklist."));
    } finally {
      setUpdatingChecklist(false);
    }
  }

  async function handleCreateHelperInvite(e: React.FormEvent) {
    e.preventDefault();
    const cleanEmail = helperEmail.trim();
    if (!cleanEmail) {
      toast.error(
        `Enter the ${terms.helper_role.toLowerCase()}'s email address so ${terms.helper_role} access is safely bound to them.`,
      );
      return;
    }
    setHelperCreating(true);
    try {
      const res = await api.createBinInvite(bin.id, {
        email: cleanEmail,
        delivery: helperDelivery,
        access_group_id: Number(parent.id),
        note: helperNote.trim() || `${terms.helper_role} invitation for ${cleanEmail}`,
        intended_role: "helper",
      });
      setHelperDeliveryResult(res);
      setCopiedLink(false);
      toast.success(
        helperDelivery === "email"
          ? `Sent ${terms.helper_role} invitation email to ${cleanEmail}.`
          : `Created single-recipient ${terms.helper_role} invitation link.`,
      );
      await Promise.all([loadChecklist(), onRefreshOverview()]);
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to create ${terms.helper_role} invitation.`));
    } finally {
      setHelperCreating(false);
    }
  }

  if (!checklist) {
    return null;
  }

  const seats = checklist.seat_summary;
  const seatBadgeText = seats.unlimited
    ? `${seats.used_accounts} account${seats.used_accounts === 1 ? "" : "s"} · Unlimited seats`
    : `${seats.used_accounts} used${seats.reserved_seats > 0 ? ` + ${seats.reserved_seats} reserved` : ""} / ${seats.max_accounts} seats (${seats.remaining_seats} left)`;

  const noSeatsLeft = !seats.unlimited && seats.remaining_seats <= 0;

  return (
    <>
      <Card className={cn(checklist.ready ? "border-emerald-500/30" : "border-primary/30")}>
        <CardContent className="flex flex-col gap-4 p-4">
          {/* Header Row */}
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <Sparkles className="text-primary h-4 w-4 shrink-0" />
              <h2 className="text-sm font-semibold">{terms.group_singular} Setup &amp; Handoff</h2>
              <Badge
                variant={checklist.ready ? "success" : "info"}
                className="text-[0.68rem] tabular-nums"
              >
                {checklist.ready
                  ? "Ready"
                  : `Setup: ${checklist.completed_steps}/${checklist.total_steps} complete`}
              </Badge>
              <Badge variant="outline" className="text-[0.68rem] tabular-nums">
                {seatBadgeText}
              </Badge>
            </div>

            <div className="flex items-center gap-1.5">
              {canManageStructure && checklist.ready && !checklist.dismissed && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  disabled={updatingChecklist}
                  onClick={() => void handleUpdateChecklist({ dismissed: true })}
                >
                  Dismiss
                </Button>
              )}
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => {
                  const next = !collapsed;
                  setCollapsed(next);
                  if (!next && checklist.dismissed && canManageStructure) {
                    void handleUpdateChecklist({ dismissed: false });
                  }
                }}
              >
                {collapsed ? (
                  <>
                    <ChevronDown className="h-3.5 w-3.5" />
                    Show Guide
                  </>
                ) : (
                  <>
                    <ChevronUp className="h-3.5 w-3.5" />
                    Hide
                  </>
                )}
              </Button>
            </div>
          </div>

          {!collapsed && (
            <div className="flex flex-col gap-4">
              {/* 4-Step Resumable Checklist */}
              <div className="grid gap-2.5 sm:grid-cols-2">
                {(checklist.steps ?? []).map((step) => (
                  <div
                    key={step.key}
                    className={cn(
                      "flex items-start justify-between gap-2 rounded-xl border px-3 py-2.5 text-xs",
                      step.completed
                        ? "border-emerald-500/25 bg-emerald-500/6"
                        : "border-border bg-surface/50",
                    )}
                  >
                    <div className="flex min-w-0 items-start gap-2">
                      {step.completed ? (
                        <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
                      ) : (
                        <Circle className="text-muted-foreground mt-0.5 h-4 w-4 shrink-0" />
                      )}
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5 font-semibold text-foreground">
                          <span>{step.title}</span>
                          {step.optional && !step.completed && (
                            <span className="text-muted-foreground font-normal">(optional)</span>
                          )}
                        </div>
                        <p className="text-muted-foreground mt-0.5 leading-snug">{step.detail}</p>
                      </div>
                    </div>

                    {canManageStructure &&
                      !step.completed &&
                      step.key === "routine_reviewed" && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          disabled={updatingChecklist}
                          onClick={() =>
                            void handleUpdateChecklist({ no_child_routines_needed: true })
                          }
                          className="shrink-0"
                        >
                          Skip
                        </Button>
                      )}
                    {canManageStructure &&
                      !step.completed &&
                      step.key === "first_approval_tested" && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          disabled={updatingChecklist}
                          onClick={() =>
                            void handleUpdateChecklist({ mark_approval_tested: true })
                          }
                          className="shrink-0"
                        >
                          Mark ready
                        </Button>
                      )}
                  </div>
                ))}
              </div>

              {/* 4 Task-Oriented Setup Paths with Account vs Profile vs Seat Impact */}
              {canManageStructure && (
                <div className="flex flex-col gap-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-foreground">
                      Add someone to {bin.name}
                    </span>
                    <span className="text-muted-foreground text-[0.72rem]">
                      Profiles share an existing login (0 extra seats) · Accounts &amp; Guests have
                      their own login (1 seat each)
                    </span>
                  </div>

                  <div className="grid gap-2.5 sm:grid-cols-2 xl:grid-cols-4">
                    {canInvitations && (
                      <button
                        type="button"
                        disabled={noSeatsLeft}
                        onClick={() => {
                          setHelperEmail("");
                          setHelperNote("");
                          setHelperDelivery("link");
                          setHelperDeliveryResult(null);
                          setHelperDialogOpen(true);
                        }}
                        className={cn(
                          "border-border bg-surface/60 hover:border-primary/40 hover:bg-primary/5 flex flex-col items-start gap-1.5 rounded-xl border p-3 text-start transition-colors",
                          noSeatsLeft && "cursor-not-allowed opacity-55",
                        )}
                      >
                        <div className="flex w-full items-center justify-between gap-2">
                          <span className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                            <ShieldCheck className="text-primary h-4 w-4 shrink-0" />
                            Invite {terms.helper_role}
                          </span>
                          <Badge variant="outline" className="px-1.5 py-0 text-[0.6rem]">
                            1 seat
                          </Badge>
                        </div>
                        <p className="text-muted-foreground text-[0.72rem] leading-snug">
                          Separate login that can approve requests and manage daily streams — bound to
                          their email.
                        </p>
                      </button>
                    )}

                    {canProfiles && (
                      <button
                        type="button"
                        onClick={handleOpenChildProfileFlow}
                        className="border-border bg-surface/60 hover:border-primary/40 hover:bg-primary/5 flex flex-col items-start gap-1.5 rounded-xl border p-3 text-start transition-colors"
                      >
                        <div className="flex w-full items-center justify-between gap-2">
                          <span className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                            <Users className="text-primary h-4 w-4 shrink-0" />
                            Add Shared Profile
                          </span>
                          <Badge variant="success" className="px-1.5 py-0 text-[0.6rem]">
                            0 seats
                          </Badge>
                        </div>
                        <p className="text-muted-foreground text-[0.72rem] leading-snug">
                          Shares an existing login (0 extra seats) with its own content rating and
                          schedule.
                        </p>
                      </button>
                    )}

                    <button
                      type="button"
                      disabled={noSeatsLeft}
                      onClick={onAddSeparateAccount}
                      className={cn(
                        "border-border bg-surface/60 hover:border-primary/40 hover:bg-primary/5 flex flex-col items-start gap-1.5 rounded-xl border p-3 text-start transition-colors",
                        noSeatsLeft && "cursor-not-allowed opacity-55",
                      )}
                    >
                      <div className="flex w-full items-center justify-between gap-2">
                        <span className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                          <UserPlus className="text-primary h-4 w-4 shrink-0" />
                          Add Separate Account
                        </span>
                        <Badge variant="outline" className="px-1.5 py-0 text-[0.6rem]">
                          1 seat
                        </Badge>
                      </div>
                      <p className="text-muted-foreground text-[0.72rem] leading-snug">
                        Independent login, password, watch history, and devices (1 seat).
                      </p>
                    </button>

                    {canInvitations && (
                      <button
                        type="button"
                        disabled={noSeatsLeft}
                        onClick={onAddTemporaryGuest}
                        className={cn(
                          "border-border bg-surface/60 hover:border-primary/40 hover:bg-primary/5 flex flex-col items-start gap-1.5 rounded-xl border p-3 text-start transition-colors",
                          noSeatsLeft && "cursor-not-allowed opacity-55",
                        )}
                      >
                        <div className="flex w-full items-center justify-between gap-2">
                          <span className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
                            <QrCode className="text-primary h-4 w-4 shrink-0" />
                            Add Temporary Guest
                          </span>
                          <Badge variant="outline" className="px-1.5 py-0 text-[0.6rem]">
                            1 seat
                          </Badge>
                        </div>
                        <p className="text-muted-foreground text-[0.72rem] leading-snug">
                          Requires an end date — automatically disables or deletes when access ends
                          (1 seat).
                        </p>
                      </button>
                    )}
                  </div>
                </div>
              )}
            </div>
          )}
        </CardContent>
      </Card>

      {/* Invite Helper Modal */}
      <Dialog open={helperDialogOpen} onOpenChange={setHelperDialogOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <ShieldCheck className="text-primary h-5 w-5" />
              Invite {terms.helper_role}
            </DialogTitle>
            <DialogDescription>
              Uses <strong>1 account seat</strong>. Creates a single-recipient invitation bound to
              their email — once they sign up, they can approve requests and manage daily streams
              without changing {terms.group_singular} structure or deleting accounts.
            </DialogDescription>
          </DialogHeader>

          {helperDeliveryResult ? (
            <div className="flex flex-col gap-3">
              <div className="border-emerald-500/30 bg-emerald-500/8 rounded-xl border p-3 text-xs">
                <p className="font-semibold text-foreground">
                  {terms.helper_role} invitation ready for{" "}
                  {helperDeliveryResult.invitation.email || helperEmail}
                </p>
                <p className="text-muted-foreground mt-1">
                  Share this personal link only with them. After they create their login,{" "}
                  {terms.helper_role} permissions activate automatically after verifying their email
                  and group.
                </p>
              </div>
              {helperDeliveryResult.claim_url && (
                <div className="flex items-center gap-2">
                  <Input
                    readOnly
                    value={helperDeliveryResult.claim_url}
                    className="font-mono text-xs"
                  />
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    onClick={async () => {
                      try {
                        await navigator.clipboard.writeText(helperDeliveryResult.claim_url);
                        setCopiedLink(true);
                        toast.success("Copied invitation link.");
                      } catch {
                        toast.error("Could not copy link.");
                      }
                    }}
                  >
                    {copiedLink ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                    {copiedLink ? "Copied" : "Copy"}
                  </Button>
                </div>
              )}
              <DialogFooter>
                <Button type="button" onClick={() => setHelperDialogOpen(false)}>
                  Done
                </Button>
              </DialogFooter>
            </div>
          ) : (
            <form onSubmit={(e) => void handleCreateHelperInvite(e)} className="flex flex-col gap-4">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="helper-inv-email">Helper&apos;s email address</Label>
                <Input
                  id="helper-inv-email"
                  type="email"
                  required
                  value={helperEmail}
                  onChange={(e) => setHelperEmail(e.target.value)}
                  placeholder="helper@example.com"
                />
                <p className="text-muted-foreground text-[0.72rem]">
                  Required so a forwarded link or different account cannot claim Helper access.
                </p>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="helper-inv-delivery">Delivery method</Label>
                <Select
                  value={helperDelivery}
                  onValueChange={(v) => setHelperDelivery(v as "link" | "email")}
                >
                  <SelectTrigger id="helper-inv-delivery">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="link">Create personal invite link</SelectItem>
                    <SelectItem value="email">Send email via Silo</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="helper-inv-note">Note (optional)</Label>
                <Input
                  id="helper-inv-note"
                  value={helperNote}
                  onChange={(e) => setHelperNote(e.target.value)}
                  placeholder={`e.g. Co-manager / ${terms.helper_role}`}
                  maxLength={120}
                />
              </div>

              <DialogFooter>
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setHelperDialogOpen(false)}
                  disabled={helperCreating}
                >
                  Cancel
                </Button>
                <Button type="submit" disabled={helperCreating}>
                  <MailPlus className="h-4 w-4" />
                  {helperCreating ? "Creating..." : "Create Helper Invite"}
                </Button>
              </DialogFooter>
            </form>
          )}
        </DialogContent>
      </Dialog>

      {/* Pick account when adding a Shared Profile */}
      <Dialog open={childPickerOpen} onOpenChange={setChildPickerOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Users className="text-primary h-5 w-5" />
              Choose Account for Shared Profile
            </DialogTitle>
            <DialogDescription>
              Shared profiles use <strong>0 extra account seats</strong> and share the selected
              account&apos;s login while keeping their own content rating ceiling and viewing
              schedule.
            </DialogDescription>
          </DialogHeader>

          <form
            onSubmit={(e) => {
              e.preventDefault();
              const chosen = adultAccounts.find((m) => m.id === selectedParentUserId);
              if (!chosen) return;
              setChildPickerOpen(false);
              onAddChildProfile(chosen);
            }}
            className="flex flex-col gap-4"
          >
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="child-parent-select">Member account</Label>
              <Select value={selectedParentUserId} onValueChange={setSelectedParentUserId}>
                <SelectTrigger id="child-parent-select">
                  <SelectValue placeholder="Select an account" />
                </SelectTrigger>
                <SelectContent>
                  {adultAccounts.map((m) => (
                    <SelectItem key={m.id} value={m.id}>
                      {m.username}
                      {m.is_manager ? " (Manager)" : ""}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setChildPickerOpen(false)}>
                Cancel
              </Button>
              <Button type="submit">Manage Profiles</Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
