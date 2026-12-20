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
} from "lucide-react";
import { useEffect, useState } from "react";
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
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  BinMemberProfileOption,
  CatalogItem,
  MovieNightPreviewResult,
} from "@/types";

const DURATION_PRESETS = [
  { minutes: 90, label: "1h 30m" },
  { minutes: 120, label: "2h" },
  { minutes: 150, label: "2h 30m" },
  { minutes: 180, label: "3h" },
] as const;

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
        setSelectedKeys(items.filter((p) => p.is_child).map((p) => p.key));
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

  // Reset preview whenever inputs change
  useEffect(() => {
    setPreview(null);
    setPreviewError(null);
  }, [selectedMovie?.content_id, selectedKeys.join(","), durationMinutes, unlockTitle]);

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
      setPreviewError(getErrorMessage(err, "Could not preview Watch Pass."));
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
                placeholder="Search Bin catalog..."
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

          {/* 2. Participating Children / Profiles */}
          <div className="flex flex-col gap-1.5">
            <Label>Who is watching? (explicit profiles only)</Label>
            <div className="border-border bg-surface/50 max-h-36 space-y-2 overflow-y-auto rounded-xl border p-3">
              {loadingProfiles ? (
                <div className="text-muted-foreground flex items-center gap-2 text-xs">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  Loading profiles...
                </div>
              ) : (
                profiles.map((p) => (
                  <div key={p.key} className="flex items-center gap-2.5">
                    <Checkbox
                      id={`mvn-prof-${p.key}`}
                      checked={selectedKeys.includes(p.key)}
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
                    </Label>
                  </div>
                ))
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
          <div className="border-border bg-surface/40 flex flex-col gap-1.5 rounded-xl border p-3">
            <div className="flex items-center gap-2.5">
              <Switch
                id="mvn-unlock-title"
                checked={unlockTitle}
                onCheckedChange={setUnlockTitle}
              />
              <Label htmlFor="mvn-unlock-title" className="cursor-pointer text-sm">
                Also temporarily unlock this title if restricted by profile rating
              </Label>
            </div>
            <p className="text-muted-foreground ps-10 text-xs">
              Separate from extra viewing time. Pre-existing permanent title permissions are never
              removed when the {terms.group_watch_pass} ends.
            </p>
          </div>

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
                        <Badge variant="success" className="text-[0.62rem]">
                          <CheckCircle2 className="h-3 w-3" />
                          Included
                        </Badge>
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
              disabled={submitting || !selectedMovie || selectedKeys.length === 0}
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
