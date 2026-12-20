import { KeyRound, Loader2, Lock, LockOpen, Plus, Shield, Trash2, User } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
import type { BinMemberView, UserProfile } from "@/types";

interface MemberProfilesDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  member: BinMemberView | null;
  readOnly: boolean;
}

const RATINGS = [
  { value: "__none__", label: "Unrestricted" },
  { value: "G", label: "G" },
  { value: "PG", label: "PG" },
  { value: "PG-13", label: "PG-13" },
  { value: "R", label: "R" },
  { value: "TV-Y", label: "TV-Y" },
  { value: "TV-Y7", label: "TV-Y7" },
  { value: "TV-G", label: "TV-G" },
  { value: "TV-PG", label: "TV-PG" },
  { value: "TV-14", label: "TV-14" },
  { value: "TV-MA", label: "TV-MA" },
];

export function MemberProfilesDialog({
  open,
  onOpenChange,
  binId,
  member,
  readOnly,
}: MemberProfilesDialogProps) {
  const [profiles, setProfiles] = useState<UserProfile[]>([]);
  const [loading, setLoading] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);

  const [pinEditingId, setPinEditingId] = useState<string | null>(null);
  const [pinValue, setPinValue] = useState("");

  // Create profile form
  const [newName, setNewName] = useState("");
  const [newPin, setNewPin] = useState("");
  const [newIsChild, setNewIsChild] = useState(false);
  const [newRating, setNewRating] = useState("__none__");
  const [creating, setCreating] = useState(false);
  const requestIdRef = useRef(0);
  const memberId = member?.id ?? null;

  const loadProfiles = useCallback(async () => {
    if (!memberId) return;
    const reqId = ++requestIdRef.current;
    setLoading(true);
    try {
      const items = await api.listMemberProfiles(binId, memberId);
      if (reqId !== requestIdRef.current) return;
      setProfiles(items);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      toast.error(getErrorMessage(err, "Failed to load profiles."));
    } finally {
      if (reqId === requestIdRef.current) {
        setLoading(false);
      }
    }
  }, [binId, memberId]);

  useEffect(() => {
    if (open && memberId) {
      setProfiles([]);
      setPinEditingId(null);
      setPinValue("");
      setNewName("");
      setNewPin("");
      setNewIsChild(false);
      setNewRating("__none__");
      void loadProfiles();
    } else {
      requestIdRef.current += 1;
      setProfiles([]);
    }
    return () => {
      requestIdRef.current += 1;
    };
  }, [open, memberId, loadProfiles]);

  async function handleClearPin(profile: UserProfile) {
    if (!member) return;
    setBusyId(profile.id);
    try {
      await api.updateMemberProfile(binId, member.id, profile.id, { clear_pin: true });
      toast.success(`Cleared PIN on "${profile.name}".`);
      await loadProfiles();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to clear PIN."));
    } finally {
      setBusyId(null);
    }
  }

  async function handleSetPin(profile: UserProfile) {
    if (!member) return;
    const trimmed = pinValue.trim();
    if (!trimmed) {
      toast.error("Enter a PIN first.");
      return;
    }
    setBusyId(profile.id);
    try {
      await api.updateMemberProfile(binId, member.id, profile.id, { pin: trimmed });
      toast.success(`Updated PIN on "${profile.name}".`);
      setPinEditingId(null);
      setPinValue("");
      await loadProfiles();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to set PIN."));
    } finally {
      setBusyId(null);
    }
  }

  async function handleDeleteProfile(profile: UserProfile) {
    if (!member) return;
    setBusyId(profile.id);
    try {
      await api.deleteMemberProfile(binId, member.id, profile.id);
      toast.success(`Deleted profile "${profile.name}".`);
      await loadProfiles();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to delete profile."));
    } finally {
      setBusyId(null);
    }
  }

  async function handleCreateProfile(e: React.FormEvent) {
    e.preventDefault();
    if (!member) return;
    const trimmed = newName.trim();
    if (!trimmed) {
      toast.error("Profile name is required.");
      return;
    }
    setCreating(true);
    try {
      await api.createMemberProfile(binId, member.id, {
        name: trimmed,
        pin: newPin.trim() || undefined,
        is_child: newIsChild,
        max_content_rating: newRating === "__none__" ? undefined : newRating,
      });
      toast.success(`Created profile "${trimmed}".`);
      setNewName("");
      setNewPin("");
      setNewIsChild(false);
      setNewRating("__none__");
      await loadProfiles();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to create profile."));
    } finally {
      setCreating(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Profiles &amp; PIN — {member?.username}</DialogTitle>
          <DialogDescription>
            Manage member profiles, content ratings, and local PIN locks for this account (max{" "}
            {member?.effective_policy.max_profiles ?? 1} profile
            {(member?.effective_policy.max_profiles ?? 1) === 1 ? "" : "s"}).
          </DialogDescription>
        </DialogHeader>

        {/* Existing profiles list */}
        <div className="space-y-2.5">
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-8 text-sm text-muted-foreground">
              <Loader2 className="h-4 w-4 animate-spin" />
              Loading profiles...
            </div>
          ) : profiles.length === 0 ? (
            <p className="text-muted-foreground py-4 text-center text-sm">
              No profiles found for this account.
            </p>
          ) : (
            profiles.map((prof) => {
              const isBusy = busyId === prof.id;
              const isEditingPin = pinEditingId === prof.id;
              return (
                <div
                  key={prof.id}
                  className="border-border bg-card/60 space-y-2.5 rounded-lg border p-3.5"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <div className="bg-secondary text-muted-foreground flex h-8 w-8 shrink-0 items-center justify-center rounded-lg">
                        {prof.is_child ? <Shield className="h-4 w-4" /> : <User className="h-4 w-4" />}
                      </div>
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="truncate text-sm font-semibold">{prof.name}</span>
                          {prof.is_primary && <Badge variant="info">Primary</Badge>}
                          {prof.is_child && <Badge variant="warning">Restricted</Badge>}
                          {prof.max_content_rating && (
                            <Badge variant="outline">{prof.max_content_rating}</Badge>
                          )}
                        </div>
                        <div className="text-muted-foreground mt-0.5 flex items-center gap-1 text-xs">
                          {prof.has_pin ? (
                            <>
                              <Lock className="h-3 w-3" />
                              PIN protected
                            </>
                          ) : (
                            <>
                              <LockOpen className="h-3 w-3" />
                              No PIN set
                            </>
                          )}
                        </div>
                      </div>
                    </div>

                    {!readOnly && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        {prof.has_pin && (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={isBusy}
                            onClick={() => void handleClearPin(prof)}
                          >
                            Clear PIN
                          </Button>
                        )}
                        <Button
                          size="sm"
                          variant="secondary"
                          disabled={isBusy}
                          onClick={() => {
                            if (isEditingPin) {
                              setPinEditingId(null);
                              setPinValue("");
                            } else {
                              setPinEditingId(prof.id);
                              setPinValue("");
                            }
                          }}
                        >
                          <KeyRound className="h-3.5 w-3.5" />
                          Set PIN
                        </Button>
                        {!prof.is_primary && (
                          <Button
                            size="icon-sm"
                            variant="outline"
                            aria-label={`Delete profile ${prof.name}`}
                            className="text-destructive hover:text-destructive"
                            disabled={isBusy}
                            onClick={() => void handleDeleteProfile(prof)}
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </Button>
                        )}
                      </div>
                    )}
                  </div>

                  {isEditingPin && !readOnly && (
                    <div className="border-border/70 flex items-center gap-2 border-t pt-2.5">
                      <Input
                        type="password"
                        inputMode="numeric"
                        value={pinValue}
                        onChange={(e) => setPinValue(e.target.value)}
                        placeholder="Enter new 4-8 digit PIN"
                        className="h-8 text-xs"
                      />
                      <Button
                        size="sm"
                        disabled={isBusy || !pinValue.trim()}
                        onClick={() => void handleSetPin(prof)}
                      >
                        Save PIN
                      </Button>
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>

        {/* + Create Profile form */}
        {!readOnly && (
          <form
            onSubmit={handleCreateProfile}
            className="border-border bg-card/40 space-y-3 rounded-lg border p-4"
          >
            <div className="text-xs font-semibold tracking-wide uppercase text-muted-foreground">
              Create Profile
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="prof-name" className="text-xs">
                  Profile Name
                </Label>
                <Input
                  id="prof-name"
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  placeholder="e.g. Guest Profile"
                  required
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="prof-pin" className="text-xs">
                  PIN (optional)
                </Label>
                <Input
                  id="prof-pin"
                  type="password"
                  inputMode="numeric"
                  value={newPin}
                  onChange={(e) => setNewPin(e.target.value)}
                  placeholder="Optional local PIN"
                />
              </div>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="prof-rating" className="text-xs">
                  Max Content Rating
                </Label>
                <Select value={newRating} onValueChange={setNewRating}>
                  <SelectTrigger id="prof-rating">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {RATINGS.map((r) => (
                      <SelectItem key={r.value} value={r.value}>
                        {r.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className="flex items-end pb-2">
                <div className="flex items-center gap-2.5">
                  <Switch
                    id="prof-child"
                    checked={newIsChild}
                    onCheckedChange={setNewIsChild}
                  />
                  <Label htmlFor="prof-child" className="cursor-pointer text-xs font-medium">
                    Restricted Profile
                  </Label>
                </div>
              </div>
            </div>
            <div className="flex justify-end">
              <Button type="submit" size="sm" disabled={creating}>
                <Plus className="h-3.5 w-3.5" />
                {creating ? "Creating..." : "Create Profile"}
              </Button>
            </div>
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}
