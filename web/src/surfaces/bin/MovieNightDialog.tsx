import {
  AlertTriangle,
  CheckCircle2,
  Clapperboard,
  Film,
  Info,
  Loader2,
  Search,
  Sparkles,
  Unlock,
  X,
} from "lucide-react";
import { useEffect, useMemo, useState } from "react";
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
import { Switch } from "@/components/ui/switch";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  BinMemberProfileOption,
  CatalogItem,
  MovieNightPreviewResult,
  MovieNightRecipientPreview,
} from "@/types";

const DURATION_PRESETS = [
  { minutes: 90, label: "1h 30m" },
  { minutes: 120, label: "2h" },
  { minutes: 150, label: "2h 30m" },
  { minutes: 180, label: "3h" },
] as const;

function ratingRank(raw?: string | null): number | null {
  switch ((raw ?? "").trim().toUpperCase()) {
    case "TV-Y":
    case "G":
    case "TV-G":
      return 1;
    case "TV-Y7":
    case "TV-Y7-FV":
      return 2;
    case "PG":
    case "TV-PG":
      return 3;
    case "PG-13":
    case "TV-14":
      return 4;
    case "R":
    case "TV-MA":
    case "NC-17":
      return 5;
    default:
      return null;
  }
}

function profileExceedsRatingCap(
  maxCap?: string | null,
  titleRating?: string | null,
): boolean {
  const capR = ratingRank(maxCap);
  const titleR = ratingRank(titleRating);
  if (capR === null || titleR === null) return false;
  return titleR > capR;
}

function makeMovieNightKey(): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `mvn_${crypto.randomUUID()}`;
  }
  return `mvn_${Date.now()}_${Math.random().toString(36).slice(2, 10)}`;
}

interface MovieNightDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  onStarted: () => Promise<void> | void;
}

export function MovieNightDialog({
  open,
  onOpenChange,
  binId,
  onStarted,
}: MovieNightDialogProps) {
  const { terms } = useTerms();
  const { capabilities: serverCaps } = useServerCapabilities();
  const canUnlockTitle = serverCaps.profiles;
  const [profiles, setProfiles] = useState<BinMemberProfileOption[]>([]);
  const [loadingProfiles, setLoadingProfiles] = useState(false);

  const [query, setQuery] = useState("");
  const [catalogItems, setCatalogItems] = useState<CatalogItem[]>([]);
  const [searchingCatalog, setSearchingCatalog] = useState(false);
  const [selectedMovie, setSelectedMovie] = useState<CatalogItem | null>(null);

  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [durationMinutes, setDurationMinutes] = useState(150);
  const [unlockTitle, setUnlockTitle] = useState(false);

  const [preview, setPreview] = useState<MovieNightPreviewResult | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState<string | null>(null);

  const [submitting, setSubmitting] = useState(false);
  const [idempotencyKey, setIdempotencyKey] = useState(makeMovieNightKey);

  useEffect(() => {
    if (!open) return;
    setQuery("");
    setSelectedMovie(null);
    setSelectedKeys([]);
    setDurationMinutes(150);
    setUnlockTitle(false);
    setPreview(null);
    setPreviewError(null);
    setIdempotencyKey(makeMovieNightKey());

    let active = true;
    setLoadingProfiles(true);
    api
      .listBinMemberProfiles(binId)
      .then((items) => {
        if (!active) return;
        setProfiles(items);
      })
      .catch(() => {
        if (active) setProfiles([]);
      })
      .finally(() => {
        if (active) setLoadingProfiles(false);
      });
    return () => {
      active = false;
    };
  }, [open, binId]);

  useEffect(() => {
    if (!open) return;
    let active = true;
    const timer = window.setTimeout(() => {
      setSearchingCatalog(true);
      api
        .searchBinCatalog(binId, query)
        .then((items) => {
          if (active) setCatalogItems(items);
        })
        .catch(() => {
          if (active) setCatalogItems([]);
        })
        .finally(() => {
          if (active) setSearchingCatalog(false);
        });
    }, 200);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [open, binId, query]);

  const selectedKeySig = selectedKeys.join(",");

  // Auto-preview whenever a title and at least one participant are selected so
  // content-rating conflicts (including Silo permanent title allowlist checks) are caught immediately.
  useEffect(() => {
    if (!open || !selectedMovie || selectedKeys.length === 0) {
      setPreview(null);
      setPreviewError(null);
      setPreviewLoading(false);
      return;
    }
    const targets = selectedKeys
      .map((key) => profiles.find((p) => p.key === key))
      .filter((p): p is BinMemberProfileOption => Boolean(p))
      .map((p) => ({ user_id: p.user_id, profile_id: p.profile_id || undefined }));
    if (targets.length === 0) {
      setPreview(null);
      return;
    }

    let active = true;
    setPreviewLoading(true);
    setPreviewError(null);
    const timer = window.setTimeout(() => {
      api
        .previewMovieNight(binId, {
          media_item_id: selectedMovie.content_id,
          title_hint: selectedMovie.title,
          targets,
          duration_minutes: durationMinutes,
          unlock_title: unlockTitle,
        })
        .then((res) => {
          if (active) setPreview(res);
        })
        .catch((err) => {
          if (active) {
            setPreview(null);
            setPreviewError(getErrorMessage(err, `Could not preview ${terms.group_watch_pass}.`));
          }
        })
        .finally(() => {
          if (active) setPreviewLoading(false);
        });
    }, 200);

    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [open, binId, selectedMovie, selectedKeySig, durationMinutes, unlockTitle, profiles, terms.group_watch_pass]);

  const previewRecipientByTarget = useMemo(() => {
    const map = new Map<string, MovieNightRecipientPreview>();
    if (!preview || !selectedMovie || preview.media_item_id !== selectedMovie.content_id) {
      return map;
    }
    for (const r of preview.recipients ?? []) {
      map.set(`${r.user_id}:${r.profile_id ?? ""}`, r);
    }
    return map;
  }, [preview, selectedMovie]);

  const ratingBlockedProfiles = useMemo(() => {
    if (!selectedMovie) return [];
    const titleRating = preview?.content_rating || selectedMovie.content_rating;
    return selectedKeys
      .map((key) => profiles.find((p) => p.key === key))
      .filter((p): p is BinMemberProfileOption => Boolean(p))
      .filter((p) => {
        const prevRec = previewRecipientByTarget.get(`${p.user_id}:${p.profile_id ?? ""}`);
        if (prevRec) {
          return prevRec.included && prevRec.needs_title_unlock;
        }
        return profileExceedsRatingCap(p.max_content_rating, titleRating);
      });
  }, [selectedMovie, selectedKeys, profiles, preview, previewRecipientByTarget]);

  const hasUnresolvedRatingBlock = !unlockTitle && ratingBlockedProfiles.length > 0;

  function removeRatingBlocked() {
    const blockedSet = new Set(ratingBlockedProfiles.map((p) => p.key));
    setSelectedKeys((prev) => prev.filter((k) => !blockedSet.has(k)));
  }

  function toggleProfile(key: string, checked: boolean) {
    setSelectedKeys((prev) =>
      checked ? (prev.includes(key) ? prev : [...prev, key]) : prev.filter((k) => k !== key),
    );
  }

  function buildTargets() {
    return selectedKeys
      .map((key) => profiles.find((p) => p.key === key))
      .filter((p): p is BinMemberProfileOption => Boolean(p))
      .map((p) => ({ user_id: p.user_id, profile_id: p.profile_id || undefined }));
  }

  async function handlePreview() {
    if (!selectedMovie) {
      toast.error("Select a title first.");
      return;
    }
    const targets = buildTargets();
    if (targets.length === 0) {
      toast.error("Select at least one member or profile.");
      return;
    }
    setPreviewLoading(true);
    setPreviewError(null);
    try {
      const res = await api.previewMovieNight(binId, {
        media_item_id: selectedMovie.content_id,
        title_hint: selectedMovie.title,
        targets,
        duration_minutes: durationMinutes,
        unlock_title: unlockTitle,
      });
      setPreview(res);
    } catch (err) {
      setPreviewError(getErrorMessage(err, `Could not preview ${terms.group_watch_pass}.`));
    } finally {
      setPreviewLoading(false);
    }
  }

  async function handleStart(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedMovie) {
      toast.error("Select a title first.");
      return;
    }
    const targets = buildTargets();
    if (targets.length === 0) {
      toast.error("Select at least one member or profile.");
      return;
    }
    if (hasUnresolvedRatingBlock) {
      toast.error(
        "Remove rating-blocked profiles or enable temporary title unlock before starting.",
      );
      return;
    }
    setSubmitting(true);
    try {
      const created = await api.createMovieNight(binId, {
        media_item_id: selectedMovie.content_id,
        title_hint: selectedMovie.title,
        targets,
        duration_minutes: durationMinutes,
        unlock_title: unlockTitle,
        idempotency_key: idempotencyKey,
      });
      toast.success(`${terms.group_watch_pass} started for "${created.media_title}".`);
      onOpenChange(false);
      await onStarted();
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to start ${terms.group_watch_pass}.`));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Clapperboard className="text-primary h-5 w-5" />
            Start {terms.group_watch_pass}
          </DialogTitle>
          <DialogDescription>
            Allow one specific title for selected members or profiles until a set end time without
            changing permanent rules.
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={(e) => void handleStart(e)} className="flex flex-col gap-4">
          {/* 1. Title Picker */}
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="mvn-search">Choose a title</Label>
            <div className="relative">
              <Search className="text-muted-foreground pointer-events-none absolute start-2.5 top-1/2 h-4 w-4 -translate-y-1/2" />
              <Input
                id="mvn-search"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={`Search ${terms.group_singular} catalog...`}
                className="ps-8"
              />
            </div>
            <div className="border-border bg-surface/40 max-h-40 space-y-1 overflow-y-auto rounded-xl border p-2">
              {searchingCatalog ? (
                <div className="text-muted-foreground flex items-center justify-center gap-2 py-4 text-xs">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  Searching catalog...
                </div>
              ) : catalogItems.length === 0 ? (
                <p className="text-muted-foreground py-4 text-center text-xs">
                  No matching titles found.
                </p>
              ) : (
                catalogItems.map((item) => {
                  const chosen = selectedMovie?.content_id === item.content_id;
                  return (
                    <button
                      key={item.content_id}
                      type="button"
                      onClick={() => setSelectedMovie(item)}
                      className={cn(
                        "flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-2 text-left text-xs transition-colors",
                        chosen
                          ? "border-primary bg-primary/12 text-foreground"
                          : "border-transparent hover:bg-accent/60",
                      )}
                    >
                      <div className="flex min-w-0 items-center gap-2">
                        <Film className="text-muted-foreground h-3.5 w-3.5 shrink-0" />
                        <span className="truncate font-semibold">{item.title}</span>
                        {item.year && (
                          <span className="text-muted-foreground tabular-nums">({item.year})</span>
                        )}
                      </div>
                      {item.content_rating && (
                        <Badge variant="outline" className="shrink-0 text-[0.65rem]">
                          {item.content_rating}
                        </Badge>
                      )}
                    </button>
                  );
                })
              )}
            </div>
          </div>

          {/* 2. Participating Members / Profiles */}
          <div className="flex flex-col gap-1.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Label>Who is watching? (explicit profiles only)</Label>
              <div className="flex items-center gap-1.5">
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={
                    loadingProfiles ||
                    profiles.length === 0 ||
                    selectedKeys.length === profiles.length
                  }
                  onClick={() => setSelectedKeys(profiles.map((p) => p.key))}
                >
                  Select all
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  disabled={selectedKeys.length === 0}
                  onClick={() => setSelectedKeys([])}
                >
                  Clear all{selectedKeys.length > 0 ? ` (${selectedKeys.length})` : ""}
                </Button>
              </div>
            </div>
            <div className="border-border bg-surface/50 max-h-36 space-y-2 overflow-y-auto rounded-xl border p-3">
              {loadingProfiles ? (
                <div className="text-muted-foreground flex items-center gap-2 text-xs">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  Loading profiles...
                </div>
              ) : (
                profiles.map((p) => {
                  const isChecked = selectedKeys.includes(p.key);
                  const isBlocked =
                    isChecked &&
                    ratingBlockedProfiles.some((bp) => bp.key === p.key);
                  return (
                    <div key={p.key} className="flex items-center gap-2.5">
                      <Checkbox
                        id={`mvn-prof-${p.key}`}
                        checked={isChecked}
                        onCheckedChange={(v) => toggleProfile(p.key, v === true)}
                      />
                      <Label
                        htmlFor={`mvn-prof-${p.key}`}
                        className="flex cursor-pointer flex-wrap items-center gap-1.5 text-sm font-normal"
                      >
                        <span className="font-medium">{p.profile_name}</span>
                        <span className="text-muted-foreground text-xs">({p.username})</span>
                        {p.is_child && (
                          <Badge variant="secondary" className="px-1.5 py-0 text-[0.65rem]">
                            Restricted
                          </Badge>
                        )}
                        {p.max_content_rating && (
                          <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem]">
                            Cap: {p.max_content_rating}
                          </Badge>
                        )}
                        {isBlocked && !unlockTitle && (
                          <Badge variant="warning" className="px-1.5 py-0 text-[0.65rem]">
                            Blocked by rating
                          </Badge>
                        )}
                        {isBlocked && unlockTitle && (
                          <Badge variant="success" className="px-1.5 py-0 text-[0.65rem]">
                            Will temp unlock
                          </Badge>
                        )}
                      </Label>
                    </div>
                  );
                })
              )}
            </div>
          </div>

          {/* 3. Hard End-Time Duration */}
          <div className="flex flex-col gap-1.5">
            <Label>Ends automatically after</Label>
            <div className="grid grid-cols-4 gap-2">
              {DURATION_PRESETS.map((opt) => (
                <button
                  key={opt.minutes}
                  type="button"
                  onClick={() => setDurationMinutes(opt.minutes)}
                  className={cn(
                    "rounded-lg border px-2 py-1.5 text-xs font-semibold tabular-nums transition-colors",
                    durationMinutes === opt.minutes
                      ? "border-primary bg-primary/15 text-foreground"
                      : "border-border bg-surface/60 text-muted-foreground hover:text-foreground",
                  )}
                >
                  {opt.label}
                </button>
              ))}
            </div>
          </div>

          {/* 4. Separate explicit opt-in for title unlock */}
          <div
            className={cn(
              "flex flex-col gap-1.5 rounded-xl border p-3 transition-colors",
              hasUnresolvedRatingBlock
                ? "border-warning/50 bg-warning/[0.07]"
                : "border-border bg-surface/40",
            )}
          >
            <div className="flex items-center gap-2.5">
              <Switch
                id="mvn-unlock-title"
                checked={unlockTitle}
                onCheckedChange={setUnlockTitle}
                disabled={!canUnlockTitle}
              />
              <Label
                htmlFor="mvn-unlock-title"
                className={cn("text-sm", canUnlockTitle ? "cursor-pointer" : "opacity-60")}
              >
                Also temporarily unlock this title if restricted by profile rating
              </Label>
            </div>
            <p className="text-muted-foreground ps-10 text-xs">
              {canUnlockTitle
                ? `Separate from extra viewing time. Pre-existing permanent title permissions are never removed when the ${terms.group_watch_pass} ends.`
                : "Requires the admin:users:profiles Silo API key scope. Remove rating-blocked profiles to proceed."}
            </p>
          </div>

          {hasUnresolvedRatingBlock && (
            <div className="border-warning/45 bg-warning/10 flex flex-col gap-2 rounded-xl border p-3 text-xs">
              <div className="text-warning-label flex items-start gap-2 font-medium">
                <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                <span>
                  {ratingBlockedProfiles
                    .map((p) =>
                      p.max_content_rating
                        ? `${p.profile_name} (Cap: ${p.max_content_rating})`
                        : p.profile_name,
                    )
                    .join(", ")}{" "}
                  {ratingBlockedProfiles.length === 1 ? "is" : "are"} blocked from watching{" "}
                  <strong>{selectedMovie?.title}</strong>
                  {(preview?.content_rating || selectedMovie?.content_rating)
                    ? ` (${preview?.content_rating || selectedMovie?.content_rating})`
                    : ""}{" "}
                  by content rating. Remove them or enable temporary title unlock to start.
                </span>
              </div>
              <div className="flex flex-wrap gap-2 ps-6">
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={removeRatingBlocked}
                >
                  <X className="h-3.5 w-3.5" />
                  Remove blocked ({ratingBlockedProfiles.length})
                </Button>
                {canUnlockTitle && (
                  <Button
                    type="button"
                    size="xs"
                    variant="default"
                    onClick={() => setUnlockTitle(true)}
                  >
                    <Unlock className="h-3.5 w-3.5" />
                    Enable temporary unlock
                  </Button>
                )}
              </div>
            </div>
          )}

          {/* 5. Preview Impact */}
          {previewError && (
            <div className="border-destructive/35 bg-destructive/10 text-destructive-label flex items-start gap-2 rounded-xl border p-3 text-xs">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
              <span>{previewError}</span>
            </div>
          )}

          {preview && (
            <div className="border-primary/30 bg-primary/[0.04] space-y-2 rounded-xl border p-3.5 text-xs">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-semibold text-foreground">{preview.summary}</span>
                {preview.content_rating && (
                  <Badge variant="outline" className="text-[0.65rem]">
                    Rated {preview.content_rating}
                  </Badge>
                )}
              </div>
              <p className="text-muted-foreground leading-relaxed">{preview.distinction_note}</p>
              <div className="space-y-1.5 pt-1">
                {(preview.recipients ?? []).map((r) => (
                  <div
                    key={`${r.user_id}:${r.profile_id ?? ""}`}
                    className="border-border/70 bg-background/80 rounded-lg border px-2.5 py-2"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-semibold">{r.display_name}</span>
                      {r.included ? (
                        r.needs_title_unlock && !unlockTitle ? (
                          <Badge variant="warning" className="text-[0.62rem]">
                            <AlertTriangle className="h-3 w-3" />
                            Blocked by rating
                          </Badge>
                        ) : (
                          <Badge variant="success" className="text-[0.62rem]">
                            <CheckCircle2 className="h-3 w-3" />
                            Included
                          </Badge>
                        )
                      ) : (
                        <Badge variant="dangerSoft" className="text-[0.62rem]">
                          Cannot include
                        </Badge>
                      )}
                    </div>
                    {r.included ? (
                      <div className="text-muted-foreground mt-0.5 space-y-0.5">
                        <div>{r.time_restriction}</div>
                        <div className="flex items-center gap-1">
                          <Unlock className="h-3 w-3 shrink-0" />
                          <span>{r.title_access_effect}</span>
                        </div>
                      </div>
                    ) : (
                      <p className="text-destructive-label mt-0.5">{r.ineligible_reason}</p>
                    )}
                  </div>
                ))}
              </div>
            </div>
          )}

          <DialogFooter className="flex-wrap gap-2">
            <Button
              type="button"
              variant="outline"
              disabled={previewLoading || !selectedMovie || selectedKeys.length === 0}
              onClick={() => void handlePreview()}
            >
              {previewLoading ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Info className="h-4 w-4" />
              )}
              Preview Impact
            </Button>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
              disabled={submitting}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              disabled={
                submitting ||
                !selectedMovie ||
                selectedKeys.length === 0 ||
                hasUnresolvedRatingBlock
              }
            >
              {submitting ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Sparkles className="h-4 w-4" />
              )}
              {submitting ? "Starting..." : `Start ${terms.group_watch_pass}`}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
