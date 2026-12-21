import {
  Clock,
  Film,
  FolderHeart,
  Gift,
  Home,
  Info,
  Loader2,
  MessageSquarePlus,
  MonitorSmartphone,
  RefreshCw,
  Search,
  Send,
  Tv,
  Unlock,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage, isAbortError } from "@/api";
import { PageHeader } from "@/components/page/PageHeader";
import { ErrorBanner, LoadingView } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
import { Textarea } from "@/components/ui/textarea";
import { formatMinutes, safeHttpUrl } from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import { MemberDevicesSection } from "@/surfaces/member/MemberDevicesSection";
import { MemberHomeSection } from "@/surfaces/member/MemberHomeSection";
import { MemberLibrarySection } from "@/surfaces/member/MemberLibrarySection";
import { MemberRequestsSection } from "@/surfaces/member/MemberRequestsSection";
import { PlaybackHelpDialog } from "@/surfaces/member/PlaybackHelpDialog";
import type {
  CatalogItem,
  MemberAsk,
  MyBinLibraryView,
  MyBinStatusView,
  Viewer,
} from "@/types";

interface MemberHubProps {
  viewer?: Viewer;
}

type MemberTab = "home" | "requests" | "devices" | "library";

const EXTRA_TIME_OPTIONS = [15, 30, 60] as const;
const PASS_DURATION_OPTIONS = [4, 24, 48] as const;

function CatalogThumb({ item }: { item: CatalogItem }) {
  const [imgFailed, setImgFailed] = useState(false);
  const raw = (item.poster_url ?? "").trim();
  const posterSrc =
    raw.startsWith("/") && !raw.startsWith("//") ? raw : safeHttpUrl(raw);
  const isTv = ["series", "tv", "show", "episode"].includes(
    (item.type ?? "").trim().toLowerCase(),
  );
  const Icon = isTv ? Tv : Film;

  if (posterSrc && !imgFailed) {
    return (
      <img
        src={posterSrc}
        alt={item.title}
        loading="lazy"
        onError={() => setImgFailed(true)}
        className="border-border h-11 w-8 shrink-0 rounded border object-cover"
      />
    );
  }
  return (
    <div className="border-border bg-surface text-muted-foreground flex h-11 w-8 shrink-0 items-center justify-center rounded border">
      <Icon className="h-4 w-4" />
    </div>
  );
}

export function MemberHub({ viewer }: MemberHubProps) {
  // Remount before rendering another profile so data and open dialogs cannot
  // survive a profile switch while an effect waits to clear them.
  return <ProfileMemberHub key={`${viewer?.user_id ?? 0}:${viewer?.profile_id ?? "primary"}`} viewer={viewer} />;
}

function ProfileMemberHub({ viewer }: MemberHubProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canArrivals = hasCap("catalog_read");
  const canTitlePass = canArrivals && hasCap("profiles");
  const canCollections = hasCap("collections");
  const profileKey = `${viewer?.user_id ?? 0}:${viewer?.profile_id ?? "primary"}`;

  const [activeTab, setActiveTab] = useState<MemberTab>("home");
  const [status, setStatus] = useState<MyBinStatusView | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Lazy-loaded Library & Details state (never loaded on default Home!)
  const [library, setLibrary] = useState<MyBinLibraryView | null>(null);
  const [libraryLoading, setLibraryLoading] = useState(false);
  const [libraryError, setLibraryError] = useState<string | null>(null);

  // Action busy states
  const [redeemingBank, setRedeemingBank] = useState(false);
  const [cancellingAskId, setCancellingAskId] = useState<string | null>(null);
  const [applyingHome, setApplyingHome] = useState(false);
  const [completingOnboarding, setCompletingOnboarding] = useState(false);

  // Ask Extra Time dialog (zero internal rule dropdowns!)
  const [askTimeOpen, setAskTimeOpen] = useState(false);
  const [askMinutes, setAskMinutes] = useState<number>(30);
  const [askTimeNote, setAskTimeNote] = useState("");
  const [submittingAskTime, setSubmittingAskTime] = useState(false);

  // Ask Title Pass dialog
  const [askPassOpen, setAskPassOpen] = useState(false);
  const [catalogQuery, setCatalogQuery] = useState("");
  const [catalogResults, setCatalogResults] = useState<CatalogItem[]>([]);
  const [catalogLoading, setCatalogLoading] = useState(false);
  const [selectedTitle, setSelectedTitle] = useState<CatalogItem | null>(null);
  const [passHours, setPassHours] = useState<number>(24);
  const [askPassNote, setAskPassNote] = useState("");
  const [submittingAskPass, setSubmittingAskPass] = useState(false);

  // HH-21: Submit Reward Request dialog (hidden when rewards disabled)
  const [rewardReqOpen, setRewardReqOpen] = useState(false);
  const [rewardPreset, setRewardPreset] = useState("");
  const [rewardNote, setRewardNote] = useState("");
  const [submittingRewardReq, setSubmittingRewardReq] = useState(false);

  // HH-20: Playback Help dialog
  const [helpOpen, setHelpOpen] = useState(false);

  const statusAbortRef = useRef<AbortController | null>(null);
  const libraryAbortRef = useRef<AbortController | null>(null);
  const statusReqIdRef = useRef(0);
  const libraryReqIdRef = useRef(0);

  const loadStatus = useCallback(async (quiet = false) => {
    statusAbortRef.current?.abort();
    const controller = new AbortController();
    statusAbortRef.current = controller;
    const reqId = ++statusReqIdRef.current;

    if (quiet) setRefreshing(true);
    else setLoading(true);
    setError(null);
    try {
      const data = await api.getMyBinStatus({ signal: controller.signal });
      if (controller.signal.aborted || reqId !== statusReqIdRef.current) return;
      setStatus(data);
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err) || reqId !== statusReqIdRef.current) {
        return;
      }
      setError(getErrorMessage(err, `Failed to load My ${terms.group_singular}.`));
    } finally {
      if (reqId === statusReqIdRef.current) {
        setLoading(false);
        setRefreshing(false);
      }
    }
  }, [terms.group_singular]);

  const loadLibrary = useCallback(async () => {
    libraryAbortRef.current?.abort();
    const controller = new AbortController();
    libraryAbortRef.current = controller;
    const reqId = ++libraryReqIdRef.current;

    setLibraryLoading(true);
    setLibraryError(null);
    try {
      const data = await api.getMyBinLibrary({ signal: controller.signal });
      if (controller.signal.aborted || reqId !== libraryReqIdRef.current) return;
      setLibrary(data);
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err) || reqId !== libraryReqIdRef.current) {
        return;
      }
      setLibraryError(getErrorMessage(err, `Failed to load ${terms.insights} & ${terms.collection_plural}.`));
    } finally {
      if (reqId === libraryReqIdRef.current) {
        setLibraryLoading(false);
      }
    }
  }, [terms.collection_plural, terms.insights]);

  // Load this profile's status and cancel its reads when the component unmounts.
  useEffect(() => {
    statusAbortRef.current?.abort();
    libraryAbortRef.current?.abort();
    setStatus(null);
    setLibrary(null);
    setError(null);
    setLibraryError(null);
    setActiveTab("home");
    setAskTimeOpen(false);
    setAskPassOpen(false);
    setRewardReqOpen(false);
    setHelpOpen(false);
    setSelectedTitle(null);
    setCatalogResults([]);
    void loadStatus(false);

    return () => {
      statusReqIdRef.current += 1;
      libraryReqIdRef.current += 1;
      statusAbortRef.current?.abort();
      libraryAbortRef.current?.abort();
    };
  }, [profileKey, loadStatus]);

  const previousAccess = useRef({ profileKey, canArrivals, canTitlePass });
  useEffect(() => {
    const previous = previousAccess.current;
    previousAccess.current = { profileKey, canArrivals, canTitlePass };
    if (
      previous.profileKey === profileKey &&
      (previous.canArrivals !== canArrivals || previous.canTitlePass !== canTitlePass)
    ) {
      // The original status omitted gated data. Re-read it when a live grant
      // changes without resetting the current tab or another profile's state.
      void loadStatus(true);
    }
    if (!canTitlePass) {
      setAskPassOpen(false);
      setSelectedTitle(null);
      setCatalogResults([]);
    }
  }, [profileKey, canArrivals, canTitlePass, loadStatus]);

  // Lazy-load Library & Details ONLY when the user opens the Library tab!
  useEffect(() => {
    if (activeTab === "library" && !library && !libraryLoading && !libraryError) {
      void loadLibrary();
    }
  }, [activeTab, library, libraryLoading, libraryError, loadLibrary]);

  // Search Bin catalog when Title Pass dialog is open
  useEffect(() => {
    if (!askPassOpen || !canTitlePass) return;
    let active = true;
    const timer = window.setTimeout(() => {
      setCatalogLoading(true);
      api
        .searchMyBinCatalogForPass(catalogQuery, 16)
        .then((items) => {
          if (active) setCatalogResults(items);
        })
        .catch(() => {
          if (active) setCatalogResults([]);
        })
        .finally(() => {
          if (active) setCatalogLoading(false);
        });
    }, 200);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [askPassOpen, catalogQuery, canTitlePass]);

  async function handleQuickRedeemBank() {
    if (!status) return;
    const step = status.quick_actions.redeem_step_minutes || status.time_bank?.redeem_step_minutes || 15;
    setRedeemingBank(true);
    try {
      // Omit rule_id so server applies strictly profile-scoped bonus automatically!
      const updatedHub = await api.redeemMyBinTimeBank({ minutes: step });
      const granted = updatedHub.time_bank?.last_granted_minutes ?? step;
      const caveat = updatedHub.time_bank?.caveat;
      if (caveat) {
        toast.info(`Added +${formatMinutes(granted)} from your ${terms.time_bank}. Note: ${caveat}`);
      } else {
        toast.success(`Added +${formatMinutes(granted)} from your ${terms.time_bank}.`);
      }
      await loadStatus(true);
    } catch (err) {
      toast.error(getErrorMessage(err, `Could not redeem time from your ${terms.time_bank}.`));
    } finally {
      setRedeemingBank(false);
    }
  }

  async function handleSubmitAskTime(e: React.FormEvent) {
    e.preventDefault();
    setSubmittingAskTime(true);
    try {
      const created = await api.createMyBinAsk({
        kind: "extra_time",
        requested_minutes: askMinutes,
        note: askTimeNote.trim() || undefined,
      });
      if (created.caveat) {
        toast.info(`Sent request for +${formatMinutes(askMinutes)}. Note: ${created.caveat}`);
      } else {
        toast.success(`Sent request for +${formatMinutes(askMinutes)} to your ${terms.manager_role}.`);
      }
      setAskTimeOpen(false);
      setAskTimeNote("");
      await loadStatus(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to submit extra-time request."));
    } finally {
      setSubmittingAskTime(false);
    }
  }

  async function handleSubmitAskPass(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedTitle) {
      toast.error("Choose a title from the list first.");
      return;
    }
    setSubmittingAskPass(true);
    try {
      await api.createMyBinAsk({
        kind: "title_pass",
        media_item_id: selectedTitle.content_id,
        media_title: selectedTitle.title,
        duration_hours: passHours,
        note: askPassNote.trim() || undefined,
      });
      toast.success(`Requested a ${passHours}h ${terms.pass_singular} for "${selectedTitle.title}".`);
      setAskPassOpen(false);
      setSelectedTitle(null);
      setAskPassNote("");
      setCatalogQuery("");
      await loadStatus(true);
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to submit ${terms.pass_singular} request.`));
    } finally {
      setSubmittingAskPass(false);
    }
  }

  async function handleSubmitRewardRequest(e: React.FormEvent) {
    e.preventDefault();
    const preset = rewardPreset.trim();
    const note = rewardNote.trim();
    if (!preset && !note) {
      toast.error(`Select a ${terms.reward} preset or describe what you completed.`);
      return;
    }
    setSubmittingRewardReq(true);
    try {
      await api.createMyBinAsk({
        kind: "reward_request",
        reward_preset_label: preset || undefined,
        requested_note: note || undefined,
        note: note || preset,
      });
      toast.success(`Submitted your ${terms.reward} request to your ${terms.manager_role}.`);
      setRewardReqOpen(false);
      setRewardPreset("");
      setRewardNote("");
      await loadStatus(true);
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to submit ${terms.reward} request.`));
    } finally {
      setSubmittingRewardReq(false);
    }
  }

  async function handleCancelAsk(ask: MemberAsk) {
    setCancellingAskId(ask.id);
    try {
      await api.cancelMyBinAsk(ask.id);
      toast.success("Cancelled your pending request.");
      await loadStatus(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Could not cancel request."));
    } finally {
      setCancellingAskId(null);
    }
  }

  async function handleApplyHome() {
    setApplyingHome(true);
    try {
      await api.applyMemberHomeLayout();
      toast.success(`Applied your ${terms.group_singular}'s recommended home screen.`);
      await loadLibrary();
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to apply home layout."));
    } finally {
      setApplyingHome(false);
    }
  }

  async function handleCompleteOnboarding(completed: boolean) {
    setCompletingOnboarding(true);
    try {
      await api.completeMemberOnboarding(completed);
      await loadStatus(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to update onboarding status."));
    } finally {
      setCompletingOnboarding(false);
    }
  }

  const pendingAsksCount = useMemo(
    () => (status?.my_asks ?? []).filter((a) => a.status === "pending").length,
    [status?.my_asks],
  );

  const tabs: ReadonlyArray<SegmentedTabItem<MemberTab>> = useMemo(
    () => [
      { value: "home", label: "Home", icon: Home },
      {
        value: "requests",
        label: "My Requests",
        icon: MessageSquarePlus,
        badge: pendingAsksCount > 0 ? pendingAsksCount : undefined,
        badgeVariant: "warning",
      },
      { value: "devices", label: "My Devices", icon: MonitorSmartphone },
      {
        value: "library",
        label: canCollections ? `${terms.insights} & ${terms.collection_plural}` : terms.insights,
        icon: FolderHeart,
      },
    ],
    [pendingAsksCount, canCollections, terms.collection_plural, terms.insights],
  );

  if (loading && !status) {
    return <LoadingView label={`Loading My ${terms.group_singular}...`} />;
  }

  if (!status) {
    return (
      <div className="space-y-4">
        <ErrorBanner
          message={error || `Could not load your ${terms.group_singular} right now.`}
          onRetry={() => void loadStatus(false)}
        />
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{status.bin.name}</Badge>
            {status.profile_name && (
              <Badge variant="outline">{status.profile_name}</Badge>
            )}
          </div>
        }
        title={`My ${terms.group_singular}`}
        subtitle={
          canTitlePass
            ? `See your watching status, request extra time or a ${terms.pass_singular}, and browse ${terms.new_arrivals}.`
            : canArrivals
              ? `See your watching status, request extra time, and browse ${terms.new_arrivals}.`
              : "See your watching status, active devices, and viewing requests."
        }
        actions={
          <Button
            type="button"
            variant="outline"
            disabled={refreshing}
            onClick={() => {
              void loadStatus(true);
              if (activeTab === "library") void loadLibrary();
            }}
          >
            <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
            Refresh
          </Button>
        }
      />

      {error && <ErrorBanner message={error} onRetry={() => void loadStatus(true)} />}

      <SegmentedTabs
        items={tabs}
        value={activeTab}
        onValueChange={setActiveTab}
        ariaLabel={`My ${terms.group_singular} sections`}
      />

      {activeTab === "home" && (
        <MemberHomeSection
          status={status}
          redeemingBank={redeemingBank}
          completingOnboarding={completingOnboarding}
          onAskExtraTime={() => {
            setAskMinutes(30);
            setAskTimeNote("");
            setAskTimeOpen(true);
          }}
          onAskTitlePass={() => {
            setSelectedTitle(null);
            setPassHours(24);
            setAskPassNote("");
            setCatalogQuery("");
            setAskPassOpen(true);
          }}
          onRequestReward={() => {
            setRewardPreset("");
            setRewardNote("");
            setRewardReqOpen(true);
          }}
          onOpenPlaybackHelp={() => setHelpOpen(true)}
          onQuickRedeemBank={() => void handleQuickRedeemBank()}
          onOpenRequestsTab={() => setActiveTab("requests")}
          onOpenDevicesTab={() => setActiveTab("devices")}
          onOpenLibraryTab={() => setActiveTab("library")}
          onCompleteOnboarding={(c) => void handleCompleteOnboarding(c)}
          onRefresh={() => void loadStatus(true)}
          refreshing={refreshing}
        />
      )}

      {activeTab === "requests" && (
        <MemberRequestsSection
          profileKey={profileKey}
          status={status}
          cancellingAskId={cancellingAskId}
          redeemingBank={redeemingBank}
          onCancelAsk={(ask) => void handleCancelAsk(ask)}
          onAskExtraTime={() => {
            setAskMinutes(30);
            setAskTimeNote("");
            setAskTimeOpen(true);
          }}
          onAskTitlePass={() => {
            setSelectedTitle(null);
            setPassHours(24);
            setAskPassNote("");
            setCatalogQuery("");
            setAskPassOpen(true);
          }}
          onRequestReward={() => {
            setRewardPreset("");
            setRewardNote("");
            setRewardReqOpen(true);
          }}
          onOpenPlaybackHelp={() => setHelpOpen(true)}
          onQuickRedeemBank={() => void handleQuickRedeemBank()}
        />
      )}

      {activeTab === "devices" && (
        <MemberDevicesSection
          profileKey={profileKey}
          onStatusChanged={() => void loadStatus(true)}
        />
      )}

      {activeTab === "library" && (
        <MemberLibrarySection
          library={library}
          loading={libraryLoading}
          error={libraryError}
          applyingHome={applyingHome}
          onRetry={() => void loadLibrary()}
          onApplyHome={() => void handleApplyHome()}
        />
      )}

      {/* Ask for More Time Dialog (zero internal rule dropdown!) */}
      <Dialog open={askTimeOpen} onOpenChange={setAskTimeOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Clock className="text-primary h-5 w-5" />
              Ask for More Time
            </DialogTitle>
            <DialogDescription>
              Send a quick request to your {terms.manager_role}. Extra time applies directly to your
              profile.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={(e) => void handleSubmitAskTime(e)} className="flex flex-col gap-4">
            {status.effective_policy?.status === "blocked" &&
              !status.effective_policy.extra_time_helps &&
              status.effective_policy.extra_time_caveat && (
                <div className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2 rounded-lg border px-3 py-2 text-xs">
                  <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <span>{status.effective_policy.extra_time_caveat}</span>
                </div>
              )}

            <div className="flex flex-col gap-1.5">
              <Label>How much extra time?</Label>
              <div className="grid grid-cols-3 gap-2">
                {EXTRA_TIME_OPTIONS.map((m) => (
                  <button
                    key={m}
                    type="button"
                    onClick={() => setAskMinutes(m)}
                    className={cn(
                      "rounded-lg border px-3 py-2 text-sm font-semibold tabular-nums transition-colors",
                      askMinutes === m
                        ? "border-primary bg-primary/15 text-foreground"
                        : "border-border bg-surface/60 text-muted-foreground hover:text-foreground",
                    )}
                  >
                    +{formatMinutes(m)}
                  </button>
                ))}
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="ask-time-note">Message (optional)</Label>
              <Textarea
                id="ask-time-note"
                value={askTimeNote}
                onChange={(e) => setAskTimeNote(e.target.value)}
                placeholder="e.g. Just finishing this episode!"
                maxLength={240}
                rows={2}
              />
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setAskTimeOpen(false)}
                disabled={submittingAskTime}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={submittingAskTime}>
                <Send className="h-4 w-4" />
                {submittingAskTime ? "Sending..." : `Ask for +${formatMinutes(askMinutes)}`}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Ask for a Title Pass Dialog */}
      <Dialog open={askPassOpen} onOpenChange={setAskPassOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Unlock className="text-primary h-5 w-5" />
              Ask for {terms.pass_singular}
            </DialogTitle>
            <DialogDescription>
              Pick a movie or show in your {terms.group_singular}&apos;s library to request
              temporary access on your profile.
            </DialogDescription>
          </DialogHeader>

          <form onSubmit={(e) => void handleSubmitAskPass(e)} className="flex flex-col gap-4">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="pass-catalog-search">Find a title</Label>
              <div className="relative">
                <Search className="text-muted-foreground pointer-events-none absolute start-2.5 top-1/2 h-4 w-4 -translate-y-1/2" />
                <Input
                  id="pass-catalog-search"
                  value={catalogQuery}
                  onChange={(e) => setCatalogQuery(e.target.value)}
                  placeholder="Search movies or shows..."
                  className="ps-8"
                />
              </div>
            </div>

            <div className="border-border bg-surface/40 max-h-52 space-y-1.5 overflow-y-auto rounded-xl border p-2">
              {catalogLoading ? (
                <div className="text-muted-foreground flex items-center justify-center gap-2 py-6 text-xs">
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  Searching library...
                </div>
              ) : catalogResults.length === 0 ? (
                <p className="text-muted-foreground py-6 text-center text-xs">
                  No matching titles found.
                </p>
              ) : (
                catalogResults.map((item) => {
                  const chosen = selectedTitle?.content_id === item.content_id;
                  return (
                    <button
                      key={item.content_id}
                      type="button"
                      onClick={() => setSelectedTitle(item)}
                      className={cn(
                        "flex w-full items-center gap-2.5 rounded-lg border px-2.5 py-1.5 text-start transition-colors",
                        chosen
                          ? "border-primary bg-primary/12"
                          : "border-transparent hover:bg-accent/60",
                      )}
                    >
                      <CatalogThumb item={item} />
                      <div className="min-w-0 flex-1">
                        <div className="truncate text-xs font-semibold">{item.title}</div>
                        <div className="text-muted-foreground flex items-center gap-1.5 text-[0.68rem]">
                          {item.year ? <span>{item.year}</span> : null}
                          {item.content_rating ? <span>· {item.content_rating}</span> : null}
                          {item.type ? <span className="capitalize">· {item.type}</span> : null}
                        </div>
                      </div>
                    </button>
                  );
                })
              )}
            </div>

            <div className="flex flex-col gap-1.5">
              <Label>{terms.pass_singular} length</Label>
              <div className="grid grid-cols-3 gap-2">
                {PASS_DURATION_OPTIONS.map((h) => (
                  <button
                    key={h}
                    type="button"
                    onClick={() => setPassHours(h)}
                    className={cn(
                      "rounded-lg border px-3 py-1.5 text-xs font-semibold transition-colors",
                      passHours === h
                        ? "border-primary bg-primary/15 text-foreground"
                        : "border-border bg-surface/60 text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {h} hours
                  </button>
                ))}
              </div>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="ask-pass-note">Note (optional)</Label>
              <Textarea
                id="ask-pass-note"
                value={askPassNote}
                onChange={(e) => setAskPassNote(e.target.value)}
                placeholder="e.g. Group watch session!"
                maxLength={240}
                rows={2}
              />
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setAskPassOpen(false)}
                disabled={submittingAskPass}
              >
                Cancel
              </Button>
              <Button type="submit" disabled={submittingAskPass || !selectedTitle}>
                <Send className="h-4 w-4" />
                {submittingAskPass ? "Sending..." : `Request ${terms.pass_singular}`}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* HH-21: Submit Reward Request Dialog */}
      <Dialog open={rewardReqOpen} onOpenChange={setRewardReqOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <Gift className="text-primary h-5 w-5" />
              Request {terms.reward}
            </DialogTitle>
            <DialogDescription>
              Let your {terms.manager_role} know what you completed. They will choose the{" "}
              {terms.reward} minutes for your {terms.time_bank}.
            </DialogDescription>
          </DialogHeader>

          <form
            onSubmit={(e) => void handleSubmitRewardRequest(e)}
            className="flex flex-col gap-4"
          >
            {(status.quick_actions.reward_presets ?? []).length > 0 && (
              <div className="flex flex-col gap-1.5">
                <Label>Quick presets</Label>
                <div className="flex flex-wrap gap-1.5">
                  {(status.quick_actions.reward_presets ?? []).map((preset) => (
                    <button
                      key={preset}
                      type="button"
                      onClick={() => setRewardPreset(rewardPreset === preset ? "" : preset)}
                      className={cn(
                        "rounded-full border px-2.5 py-1 text-xs font-medium transition-colors",
                        rewardPreset === preset
                          ? "border-primary bg-primary/15 text-foreground"
                          : "border-border bg-surface/60 text-muted-foreground hover:text-foreground",
                      )}
                    >
                      {preset}
                    </button>
                  ))}
                </div>
              </div>
            )}

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="reward-req-note">What did you finish?</Label>
              <Textarea
                id="reward-req-note"
                value={rewardNote}
                onChange={(e) => setRewardNote(e.target.value)}
                placeholder="e.g. Completed assigned task"
                maxLength={240}
                rows={2}
              />
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setRewardReqOpen(false)}
                disabled={submittingRewardReq}
              >
                Cancel
              </Button>
              <Button
                type="submit"
                disabled={submittingRewardReq || (!rewardPreset.trim() && !rewardNote.trim())}
              >
                <Send className="h-4 w-4" />
                {submittingRewardReq ? "Submitting..." : `Request ${terms.reward}`}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* HH-20: Playback Help Dialog */}
      <PlaybackHelpDialog
        open={helpOpen}
        onOpenChange={setHelpOpen}
        onAskExtraTime={
          status.quick_actions.can_ask_extra_time
            ? () => {
                setAskMinutes(30);
                setAskTimeNote("");
                setAskTimeOpen(true);
              }
            : undefined
        }
        onOpenDevicesTab={() => setActiveTab("devices")}
      />
    </div>
  );
}
