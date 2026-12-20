import {
  BookOpen,
  Check,
  Copy,
  Link2,
  MailPlus,
  Minus,
  Plus,
  Power,
  QrCode,
  RefreshCw,
  Shuffle,
  Ticket,
  Trash2,
  X,
} from "lucide-react";
import QRCode from "qrcode";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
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
import { formatDateTime, formatLimit, formatRelativeTime, pct } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { GuestPassDialog } from "@/surfaces/bin/GuestPassDialog";
import { InviteQrDialog } from "@/surfaces/bin/InviteQrDialog";
import { BinOnboardingEditor } from "@/surfaces/bin/BinOnboardingEditor";
import type { InvitationDelivery, InviteCode, BinInvitesView, BinOverview } from "@/types";

interface BinInvitesTabProps {
  overview: BinOverview;
  onRefresh: () => Promise<void> | void;
}

function randomCode(): string {
  const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789";
  let out = "BIN-";
  for (let i = 0; i < 6; i++) {
    out += chars[Math.floor(Math.random() * chars.length)];
  }
  return out;
}

function invitationBadgeVariant(status: string) {
  switch (status.toLowerCase()) {
    case "pending":
      return "warning" as const;
    case "accepted":
    case "claimed":
      return "success" as const;
    case "revoked":
    case "expired":
      return "dangerSoft" as const;
    default:
      return "secondary" as const;
  }
}

export function BinInvitesTab({ overview, onRefresh }: BinInvitesTabProps) {
  const { terms } = useTerms();
  const { bin, parent_group: parent } = overview;
  const subGroups = overview.sub_groups ?? [];
  const isHelper = overview.viewer_role === "helper";
  const readOnly = overview.read_only_profile || isHelper;

  const [activeTab, setActiveTab] = useState<"invites" | "onboarding">("invites");
  const [data, setData] = useState<BinInvitesView | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  // Create invite form
  const [delivery, setDelivery] = useState<"link" | "email">("link");
  const [targetGroupId, setTargetGroupId] = useState(parent.id);
  const [intendedRole, setIntendedRole] = useState<"member" | "helper">("member");
  const [email, setEmail] = useState("");
  const [note, setNote] = useState("");
  const [creatingInvite, setCreatingInvite] = useState(false);
  const [completingHelperId, setCompletingHelperId] = useState<string | null>(null);
  const [lastDelivery, setLastDelivery] = useState<InvitationDelivery | null>(null);
  const [claimQrThumb, setClaimQrThumb] = useState("");
  const [copiedUrl, setCopiedUrl] = useState(false);
  const [revokingId, setRevokingId] = useState<string | null>(null);

  // Create & manage invite codes
  const [codeValue, setCodeValue] = useState("");
  const [codeLabel, setCodeLabel] = useState(bin.name);
  const [codeGroupId, setCodeGroupId] = useState(parent.id);
  const [codeNote, setCodeNote] = useState("");
  const [codeMaxUses, setCodeMaxUses] = useState("2");
  const [creatingCode, setCreatingCode] = useState(false);
  const [busyCodeId, setBusyCodeId] = useState<string | null>(null);
  const [deletingCode, setDeletingCode] = useState<InviteCode | null>(null);
  const [deleteCodeBusy, setDeleteCodeBusy] = useState(false);

  // QR & Guest Pass dialogs
  const [guestPassOpen, setGuestPassOpen] = useState(false);
  const [qrModal, setQrModal] = useState<{
    title: string;
    subtitle?: string;
    url: string;
    code?: string;
  } | null>(null);
  const requestIdRef = useRef(0);

  const load = useCallback(async () => {
    const reqId = ++requestIdRef.current;
    setLoading(true);
    setError(null);
    try {
      const res = await api.getBinInvitesAndRequests(bin.id);
      if (reqId !== requestIdRef.current) return;
      setData(res);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      setError(getErrorMessage(err, "Failed to load Bin invitations."));
    } finally {
      if (reqId === requestIdRef.current) {
        setLoading(false);
      }
    }
  }, [bin.id]);

  useEffect(() => {
    setData(null);
    setTargetGroupId(parent.id);
    setCodeGroupId(parent.id);
    setCodeLabel(bin.name);
    setLastDelivery(null);
    void load();
    return () => {
      requestIdRef.current += 1;
    };
  }, [bin.id, bin.name, parent.id, load]);

  useEffect(() => {
    const claimUrl = lastDelivery?.claim_url;
    if (!claimUrl) {
      setClaimQrThumb("");
      return;
    }
    let cancelled = false;
    QRCode.toDataURL(claimUrl, {
      width: 112,
      margin: 1,
      color: { dark: "#09090b", light: "#ffffff" },
    })
      .then((dataUrl) => {
        if (!cancelled) setClaimQrThumb(dataUrl);
      })
      .catch(() => {
        if (!cancelled) setClaimQrThumb("");
      });
    return () => {
      cancelled = true;
    };
  }, [lastDelivery?.claim_url]);

  const groupNameById = useMemo(() => {
    const map = new Map<string, string>();
    map.set(parent.id, parent.name);
    for (const sg of subGroups) map.set(sg.id, sg.name);
    return map;
  }, [parent, subGroups]);

  const invitations = data?.invitations ?? [];
  const inviteCodes = data?.invite_codes ?? [];
  const inviteMeta = data?.invite_meta ?? {};

  async function copyText(text: string, label: string): Promise<boolean> {
    try {
      await navigator.clipboard.writeText(text);
      toast.success(`Copied ${label} to clipboard.`);
      return true;
    } catch {
      toast.error("Could not access clipboard.");
      return false;
    }
  }

  async function handleCreateInvite(e: React.FormEvent) {
    e.preventDefault();
    if ((delivery === "email" || intendedRole === "helper") && !email.trim()) {
      toast.error(
        intendedRole === "helper"
          ? `An email address is required for a ${terms.helper_role} invitation.`
          : "Email address is required for email invitations.",
      );
      return;
    }
    setCreatingInvite(true);
    try {
      const res = await api.createBinInvite(bin.id, {
        delivery,
        email: email.trim(),
        access_group_id: intendedRole === "helper" ? Number(parent.id) : Number(targetGroupId),
        note: note.trim(),
        intended_role: intendedRole,
      });
      setLastDelivery(res);
      setCopiedUrl(false);
      setEmail("");
      setNote("");
      setIntendedRole("member");
      toast.success(
        intendedRole === "helper"
          ? `Created single-recipient ${terms.helper_role} invitation.`
          : delivery === "link"
            ? "Created shareable invitation link."
            : `Sent invitation email to ${res.invitation.email}.`,
      );
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to create invitation."));
    } finally {
      setCreatingInvite(false);
    }
  }

  async function handleCompleteHelperInvite(inviteId: string) {
    setCompletingHelperId(inviteId);
    try {
      const res = await api.completeHelperInvite(bin.id, inviteId);
      toast.success(`Activated ${terms.helper_role} role for ${res.username}.`);
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      toast.error(getErrorMessage(err, `Could not finalize ${terms.helper_role} role.`));
    } finally {
      setCompletingHelperId(null);
    }
  }

  async function handleRevokeInvite(inviteId: string) {
    setRevokingId(inviteId);
    try {
      await api.revokeBinInvite(bin.id, inviteId);
      toast.success("Revoked invitation.");
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to revoke invitation."));
    } finally {
      setRevokingId(null);
    }
  }

  async function handleCreateCode(e: React.FormEvent) {
    e.preventDefault();
    const clean = codeValue.trim();
    if (!clean) {
      toast.error("Enter or generate an invite code.");
      return;
    }
    setCreatingCode(true);
    try {
      await api.createBinInviteCode(bin.id, {
        code: clean,
        label: codeLabel.trim() || bin.name,
        note: codeNote.trim(),
        access_group_id: Number(codeGroupId),
        max_uses: Math.max(1, Number.parseInt(codeMaxUses, 10) || 1),
      });
      toast.success(`Created signup invite code "${clean}".`);
      setCodeValue("");
      setCodeNote("");
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to create invite code."));
    } finally {
      setCreatingCode(false);
    }
  }

  async function handleTopUpCode(codeId: string) {
    setBusyCodeId(codeId);
    try {
      const updated = await api.topUpBinInviteCode(bin.id, codeId, 1);
      toast.success(`Added +1 use to "${updated.code}" (${updated.use_count}/${updated.max_uses}).`);
      await load();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to top up invite code."));
    } finally {
      setBusyCodeId(null);
    }
  }

  async function handleDecrementCodeUses(c: InviteCode) {
    const nextUses = c.max_uses - 1;
    if (nextUses < Math.max(1, c.use_count)) return;
    setBusyCodeId(c.id);
    try {
      const updated = await api.updateBinInviteCode(bin.id, c.id, { max_uses: nextUses });
      toast.success(
        `Updated "${updated.code}" max uses to ${updated.max_uses} (${updated.use_count}/${updated.max_uses}).`,
      );
      await load();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to reduce invite code uses."));
    } finally {
      setBusyCodeId(null);
    }
  }

  async function handleToggleCodeEnabled(c: InviteCode) {
    setBusyCodeId(c.id);
    try {
      const updated = await api.updateBinInviteCode(bin.id, c.id, { enabled: !c.enabled });
      toast.success(
        updated.enabled
          ? `Enabled invite code "${updated.code}".`
          : `Disabled invite code "${updated.code}".`,
      );
      await load();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update invite code status."));
    } finally {
      setBusyCodeId(null);
    }
  }

  async function handleConfirmDeleteCode() {
    if (!deletingCode) return;
    setDeleteCodeBusy(true);
    try {
      await api.deleteBinInviteCode(bin.id, deletingCode.id);
      toast.success(`Deleted signup invite code "${deletingCode.code}".`);
      setDeletingCode(null);
      await Promise.all([load(), onRefresh()]);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to delete invite code."));
    } finally {
      setDeleteCodeBusy(false);
    }
  }

  if (loading && !data) {
    return <LoadingView label="Loading Bin invitations..." />;
  }

  const remainingSeats =
    bin.max_accounts > 0
      ? Math.max(0, bin.max_accounts - (overview.members?.length ?? 0))
      : null;
  const seatsFull = remainingSeats !== null && remainingSeats <= 0;
  const pendingInvitesCount = data
    ? invitations.filter((inv) => inv.status.toLowerCase() === "pending").length
    : overview.pending_invites_count;

  const inviteTabs: ReadonlyArray<SegmentedTabItem<"invites" | "onboarding">> = [
    {
      value: "invites",
      label: "Invites & Codes",
      icon: MailPlus,
      badge: pendingInvitesCount,
    },
    {
      value: "onboarding",
      label: "Welcome & Guidelines",
      icon: BookOpen,
    },
  ];

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{bin.name}</Badge>
            <Badge variant="outline" className="tabular-nums">
              {overview.members?.length ?? 0} / {formatLimit(bin.max_accounts)} accounts used
            </Badge>
          </div>
        }
        title="Invites & Onboarding"
        subtitle={`Invite new ${terms.group_singular} members with claim links, email invites, signup codes, QR ${terms.guest_pass.toLowerCase()}es, and welcome guidelines.`}
        actions={
          <>
            <Button variant="outline" onClick={() => void load()} disabled={loading}>
              <RefreshCw className={`h-4 w-4 ${loading ? "animate-spin" : ""}`} />
              Refresh
            </Button>
            {!readOnly && (
              <Button
                variant="secondary"
                disabled={seatsFull}
                onClick={() => setGuestPassOpen(true)}
              >
                <QrCode className="h-4 w-4" />
                QR {terms.guest_pass}
              </Button>
            )}
          </>
        }
      />

      {error && <ErrorBanner message={error} onRetry={() => void load()} />}

      <SegmentedTabs
        size="sm"
        items={inviteTabs}
        value={activeTab}
        onValueChange={setActiveTab}
        ariaLabel="Invites and onboarding sections"
      />

      {activeTab === "onboarding" ? (
        <BinOnboardingEditor
          binId={bin.id}
          binName={bin.name}
          subGroups={overview.sub_groups ?? []}
          readOnly={readOnly}
        />
      ) : (
        <>
          {/* Copyable Claim URL Banner with QR Code */}
      {lastDelivery?.claim_url && (
        <div className="border-success/35 bg-success/10 flex flex-col gap-3 rounded-xl border p-4 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex min-w-0 flex-1 items-start gap-3">
            {claimQrThumb && (
              <button
                type="button"
                title="Expand QR code"
                onClick={() =>
                  setQrModal({
                    title: "One-Time Claim Link QR",
                    subtitle: lastDelivery.invitation.email
                      ? `For ${lastDelivery.invitation.email} — scan to open the onboarding link.`
                      : "Scan on a phone or tablet to claim this one-time Bin invitation.",
                    url: lastDelivery.claim_url,
                  })
                }
                className="shrink-0 rounded-lg bg-white p-1.5 shadow-xs transition-transform hover:scale-105"
              >
                <img
                  src={claimQrThumb}
                  alt="Claim link QR code"
                  className="block h-16 w-16"
                />
              </button>
            )}
            <div className="min-w-0 flex-1 space-y-1">
              <div className="text-success-label flex items-center gap-2 text-sm font-semibold">
                <Link2 className="h-4 w-4 shrink-0" />
                Shareable Claim Link Ready
              </div>
              <p className="text-muted-foreground text-xs">
                Share this private one-time onboarding link or scan the QR code:
              </p>
              <code className="border-border bg-background/80 block truncate rounded-md border px-2.5 py-1.5 font-mono text-xs text-foreground">
                {lastDelivery.claim_url}
              </code>
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-2">
            <Button
              size="sm"
              onClick={async () => {
                const ok = await copyText(lastDelivery.claim_url, "claim URL");
                if (ok) setCopiedUrl(true);
              }}
            >
              {copiedUrl ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
              {copiedUrl ? "Copied" : "Copy Link"}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() =>
                setQrModal({
                  title: "One-Time Claim Link QR",
                  subtitle: lastDelivery.invitation.email
                    ? `For ${lastDelivery.invitation.email} — scan to open the onboarding link.`
                    : "Scan on a phone or tablet to claim this one-time Bin invitation.",
                  url: lastDelivery.claim_url,
                })
              }
            >
              <QrCode className="h-3.5 w-3.5" />
              Show QR Code
            </Button>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label="Dismiss claim link"
              onClick={() => setLastDelivery(null)}
            >
              <X className="h-4 w-4" />
            </Button>
          </div>
        </div>
      )}

      {/* SECTION 1: Bin Invitations */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <MailPlus className="text-muted-foreground h-4 w-4" />
            Bin Invitations
          </CardTitle>
          <CardDescription>
            Send an email invitation or generate a direct claim link assigned to this{" "}
            {terms.group_singular} or a specific {terms.subgroup_singular}.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-6">
          {!readOnly && (
            <form
              onSubmit={handleCreateInvite}
              className="border-border bg-surface/50 grid gap-3 rounded-xl border p-4 sm:grid-cols-2 lg:grid-cols-6 lg:items-end"
            >
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="inv-role" className="text-xs whitespace-nowrap">
                  Intended Role
                </Label>
                <Select
                  value={intendedRole}
                  onValueChange={(v) => {
                    const next = v as "member" | "helper";
                    setIntendedRole(next);
                    if (next === "helper") setTargetGroupId(parent.id);
                  }}
                >
                  <SelectTrigger id="inv-role">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="member">Member (1 seat)</SelectItem>
                    <SelectItem value="helper">{terms.helper_role} (1 seat)</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="inv-delivery" className="text-xs whitespace-nowrap">
                  Delivery Method
                </Label>
                <Select
                  value={delivery}
                  onValueChange={(v) => setDelivery(v as "link" | "email")}
                >
                  <SelectTrigger id="inv-delivery">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="link">Shareable Claim Link</SelectItem>
                    <SelectItem value="email">Email Invitation</SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="inv-group" className="text-xs whitespace-nowrap">
                  Target Group
                </Label>
                <Select
                  value={intendedRole === "helper" ? parent.id : targetGroupId}
                  onValueChange={setTargetGroupId}
                  disabled={intendedRole === "helper"}
                >
                  <SelectTrigger id="inv-group">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={parent.id}>{parent.name} (Parent)</SelectItem>
                    {subGroups.map((sg) => (
                      <SelectItem key={sg.id} value={sg.id}>
                        {sg.name} ({terms.subgroup_singular})
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="inv-email" className="text-xs whitespace-nowrap">
                  {delivery === "email" || intendedRole === "helper"
                    ? "Recipient Email"
                    : "Recipient Hint"}
                </Label>
                <Input
                  id="inv-email"
                  type={delivery === "email" || intendedRole === "helper" ? "email" : "text"}
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  placeholder={
                    intendedRole === "helper"
                      ? "helper@example.com (required)"
                      : delivery === "email"
                        ? "friend@example.com"
                        : "Optional (e.g. Jordan)"
                  }
                  required={delivery === "email" || intendedRole === "helper"}
                />
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="inv-note" className="text-xs whitespace-nowrap">
                  Note
                </Label>
                <Input
                  id="inv-note"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  placeholder="Optional welcome note"
                />
              </div>

              <Button type="submit" disabled={creatingInvite}>
                <Plus className="h-4 w-4" />
                {creatingInvite ? "Creating..." : "Create Invite"}
              </Button>
            </form>
          )}

          {invitations.length === 0 ? (
            <EmptyPanel
              icon={MailPlus}
              title="No invitations yet"
              description="Create a claim link or email invitation above to invite someone into this Bin."
            />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Recipient / Note</TableHead>
                  <TableHead>Delivery</TableHead>
                  <TableHead>Group</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead>Expires</TableHead>
                  <TableHead className="text-end">Action</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {invitations.map((inv) => {
                  const meta = inviteMeta[inv.id];
                  const isHelperInvite = meta?.intended_role === "helper";
                  const helperClaimed = Boolean(meta?.claimed_at);
                  const isRedeemed = ["accepted", "claimed", "redeemed", "completed", "used"].includes(
                    (inv.status || "").toLowerCase(),
                  );
                  return (
                  <TableRow key={inv.id}>
                    <TableCell>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-medium">{inv.email || inv.note || "Link invite"}</span>
                        {isHelperInvite && (
                          <Badge variant={helperClaimed ? "success" : "info"} className="px-1.5 py-0 text-[0.65rem]">
                            {helperClaimed ? `${terms.helper_role} Active` : terms.helper_role}
                          </Badge>
                        )}
                      </div>
                      {inv.email && inv.note && (
                        <div className="text-muted-foreground text-xs">{inv.note}</div>
                      )}
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline" className="capitalize">
                        {inv.delivery || "link"}
                      </Badge>
                    </TableCell>
                    <TableCell className="text-xs">
                      {(inv.access_group_id && groupNameById.get(inv.access_group_id)) ||
                        parent.name}
                    </TableCell>
                    <TableCell>
                      <Badge variant={invitationBadgeVariant(inv.status)} className="capitalize">
                        {inv.status}
                      </Badge>
                    </TableCell>
                    <TableCell
                      className="text-muted-foreground text-xs tabular-nums"
                      title={formatDateTime(inv.expires_at)}
                    >
                      {formatRelativeTime(inv.expires_at)}
                    </TableCell>
                    <TableCell className="text-end">
                      {!readOnly && inv.status === "pending" ? (
                        <Button
                          size="sm"
                          variant="outline"
                          className="text-destructive hover:text-destructive"
                          disabled={revokingId === inv.id}
                          onClick={() => void handleRevokeInvite(inv.id)}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          Revoke
                        </Button>
                      ) : !readOnly && isHelperInvite && !helperClaimed && isRedeemed ? (
                        <Button
                          size="sm"
                          variant="secondary"
                          disabled={completingHelperId === inv.id}
                          onClick={() => void handleCompleteHelperInvite(inv.id)}
                        >
                          <Check className="h-3.5 w-3.5" />
                          {completingHelperId === inv.id ? "Activating..." : "Activate Helper"}
                        </Button>
                      ) : (
                        <span className="text-muted-foreground text-xs">—</span>
                      )}
                    </TableCell>
                  </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      {/* SECTION 2: Bin Signup Invite Codes */}
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Ticket className="text-muted-foreground h-4 w-4" />
            Bin Signup Invite Codes
          </CardTitle>
          <CardDescription>
            Reusable signup codes bounded by your remaining Bin account seats
            {remainingSeats !== null ? ` (${remainingSeats} seats remaining)` : ""}.
          </CardDescription>
        </CardHeader>
        <CardContent className="space-y-6">
          {!readOnly && (
            <form
              onSubmit={handleCreateCode}
              className="border-border bg-surface/50 grid gap-3 rounded-xl border p-4 sm:grid-cols-2 lg:grid-cols-6 lg:items-end"
            >
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="code-str" className="text-xs whitespace-nowrap">
                  Code
                </Label>
                <div className="flex gap-1.5">
                  <Input
                    id="code-str"
                    value={codeValue}
                    onChange={(e) => setCodeValue(e.target.value.toUpperCase())}
                    placeholder="BIN-ABC123"
                    className="font-mono"
                    required
                  />
                  <Button
                    type="button"
                    size="icon"
                    variant="outline"
                    title="Generate random code"
                    aria-label="Generate random code"
                    onClick={() => setCodeValue(randomCode())}
                  >
                    <Shuffle className="h-4 w-4" />
                  </Button>
                </div>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="code-group" className="text-xs whitespace-nowrap">
                  Target Group
                </Label>
                <Select value={codeGroupId} onValueChange={setCodeGroupId}>
                  <SelectTrigger id="code-group">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={parent.id}>{parent.name} (Parent)</SelectItem>
                    {subGroups.map((sg) => (
                      <SelectItem key={sg.id} value={sg.id}>
                        {sg.name} ({terms.subgroup_singular})
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="code-label" className="text-xs whitespace-nowrap">
                  Label
                </Label>
                <Input
                  id="code-label"
                  value={codeLabel}
                  onChange={(e) => setCodeLabel(e.target.value)}
                  placeholder={bin.name}
                />
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="code-note" className="text-xs whitespace-nowrap">
                  Note
                </Label>
                <Input
                  id="code-note"
                  value={codeNote}
                  onChange={(e) => setCodeNote(e.target.value)}
                  placeholder="Optional note (e.g. Shared tablets)"
                />
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="code-uses" className="text-xs whitespace-nowrap">
                  Max Uses
                </Label>
                <Input
                  id="code-uses"
                  type="number"
                  min={1}
                  max={remainingSeats !== null ? Math.max(1, remainingSeats) : 50}
                  value={codeMaxUses}
                  onChange={(e) => setCodeMaxUses(e.target.value)}
                />
              </div>

              <Button type="submit" disabled={creatingCode}>
                <Plus className="h-4 w-4" />
                {creatingCode ? "Creating..." : "Create Code"}
              </Button>
            </form>
          )}

          {inviteCodes.length === 0 ? (
            <EmptyPanel
              icon={Ticket}
              title="No signup invite codes"
              description={`Create a ${terms.group_singular} signup code above to let multiple recipients register directly into this ${terms.group_singular} or a specific ${terms.subgroup_singular}.`}
            />
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Code &amp; Link</TableHead>
                  <TableHead>Label / Note</TableHead>
                  <TableHead>Group</TableHead>
                  <TableHead>Uses</TableHead>
                  <TableHead>Status</TableHead>
                  <TableHead className="text-end">Action</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {inviteCodes.map((c) => {
                  const usedPct = pct(c.use_count, c.max_uses);
                  const signupPath = `/signup?code=${encodeURIComponent(c.code)}`;
                  const signupUrl = `${window.location.origin}${signupPath}`;
                  const isBusy = busyCodeId === c.id;
                  const canDecrement = c.max_uses > Math.max(1, c.use_count);
                  return (
                    <TableRow key={c.id}>
                      <TableCell>
                        <div className="space-y-1">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <code className="border-border bg-secondary rounded border px-2 py-0.5 font-mono text-xs font-semibold">
                              {c.code}
                            </code>
                            <Button
                              size="xs"
                              variant="outline"
                              title={signupUrl}
                              aria-label={`Copy signup URL for ${c.code}`}
                              onClick={() =>
                                void copyText(signupUrl, `signup link for ${c.code}`)
                              }
                            >
                              <Copy className="h-3 w-3" />
                              Copy URL
                            </Button>
                            <Button
                              size="xs"
                              variant="outline"
                              title={`Show QR code for ${c.code}`}
                              aria-label={`Show QR code for ${c.code}`}
                              onClick={() =>
                                setQrModal({
                                  title: `Signup Invite QR — ${c.label || bin.name}`,
                                  subtitle: `Scan to open Silo signup with code ${c.code} pre-filled.`,
                                  url: signupUrl,
                                  code: c.code,
                                })
                              }
                            >
                              <QrCode className="h-3 w-3" />
                              QR
                            </Button>
                          </div>
                          <div>
                            <a
                              href={signupUrl}
                              target="_blank"
                              rel="noopener noreferrer"
                              title={signupUrl}
                              className="text-muted-foreground hover:text-primary inline-block max-w-[260px] truncate font-mono text-[0.6875rem] hover:underline"
                            >
                              {signupPath}
                            </a>
                          </div>
                        </div>
                      </TableCell>
                      <TableCell className="text-sm">
                        <div className="font-medium">{c.label || bin.name}</div>
                        {c.note && (
                          <div className="text-muted-foreground mt-0.5 text-xs">{c.note}</div>
                        )}
                      </TableCell>
                      <TableCell className="text-xs">
                        <Badge variant="outline">
                          {(c.access_group_id && groupNameById.get(c.access_group_id)) ||
                            parent.name}
                        </Badge>
                      </TableCell>
                      <TableCell className="min-w-[140px]">
                        <div className="flex items-center justify-between text-xs tabular-nums">
                          <span>
                            {c.use_count} / {c.max_uses}
                          </span>
                        </div>
                        <Progress value={usedPct} className="mt-1.5" />
                      </TableCell>
                      <TableCell>
                        <Badge variant={c.enabled ? "success" : "secondary"}>
                          {c.enabled ? "Active" : "Disabled"}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-end whitespace-nowrap">
                        {!readOnly ? (
                          <div className="flex items-center justify-end gap-1.5">
                            <Button
                              size="sm"
                              variant="outline"
                              disabled={isBusy || !canDecrement}
                              title={
                                canDecrement
                                  ? "Remove 1 max use"
                                  : "Cannot reduce below current uses (min 1)"
                              }
                              aria-label={`Remove 1 use from ${c.code}`}
                              onClick={() => void handleDecrementCodeUses(c)}
                            >
                              <Minus className="h-3.5 w-3.5" />1
                            </Button>
                            <Button
                              size="sm"
                              variant="outline"
                              disabled={isBusy}
                              onClick={() => void handleTopUpCode(c.id)}
                            >
                              <Plus className="h-3.5 w-3.5" />1 Use
                            </Button>
                            <Button
                              size="sm"
                              variant="outline"
                              disabled={isBusy}
                              onClick={() => void handleToggleCodeEnabled(c)}
                            >
                              <Power className="h-3.5 w-3.5" />
                              {c.enabled ? "Disable" : "Enable"}
                            </Button>
                            <Button
                              size="icon-sm"
                              variant="outline"
                              disabled={isBusy}
                              aria-label={`Delete invite code ${c.code}`}
                              className="text-destructive hover:text-destructive"
                              onClick={() => setDeletingCode(c)}
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </Button>
                          </div>
                        ) : (
                          <span className="text-muted-foreground text-xs">—</span>
                        )}
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
        </>
      )}

      <GuestPassDialog
        open={guestPassOpen}
        onOpenChange={setGuestPassOpen}
        overview={overview}
        onCreated={async () => {
          await Promise.all([load(), onRefresh()]);
        }}
      />

      <InviteQrDialog
        open={qrModal !== null}
        onOpenChange={(open) => !open && setQrModal(null)}
        title={qrModal?.title ?? "Invite QR Code"}
        subtitle={qrModal?.subtitle}
        url={qrModal?.url ?? ""}
        code={qrModal?.code}
        binName={bin.name}
      />

      <ConfirmActionDialog
        open={deletingCode !== null}
        onOpenChange={(open) => !open && setDeletingCode(null)}
        title={`Delete invite code "${deletingCode?.code ?? ""}"?`}
        description="This permanently deletes the signup invite code so it can no longer be redeemed. Existing members who already signed up are unaffected."
        confirmLabel="Delete Code"
        busy={deleteCodeBusy}
        onConfirm={handleConfirmDeleteCode}
      />
    </div>
  );
}
