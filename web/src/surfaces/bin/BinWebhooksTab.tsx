import {
  Activity,
  AlertTriangle,
  Check,
  CheckCircle2,
  Clock,
  Copy,
  Crown,
  Film,
  Flame,
  Globe,
  Info,
  KeyRound,
  Loader2,
  MessageSquare,
  OctagonX,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Send,
  ShieldCheck,
  Sparkles,
  Timer,
  Trash2,
  Webhook,
  Zap,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { PageHeader } from "@/components/page/PageHeader";
import { ConfirmActionDialog, EmptyPanel, ErrorBanner, LoadingView } from "@/components/StateScreens";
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
import { Switch } from "@/components/ui/switch";
import { formatDateTime, formatMinutes, formatRelativeTime } from "@/lib/format";
import { useServerCapabilities } from "@/lib/capabilities";
import { useTerms } from "@/lib/terminology";
import {
  WEBHOOK_DAY_OPTIONS,
  WEBHOOK_HOUR_OPTIONS,
  WebhookDestinationDialog,
} from "@/surfaces/bin/WebhookDestinationDialog";
import type {
  BinOverview,
  BinWebhooksView,
  WebhookDestinationMutationResult,
  WebhookDestinationView,
  WebhookEventDescriptor,
} from "@/types";

const MAX_DESTINATIONS = 10;
const COLLAPSED_EVENT_LIMIT = 6;

interface BinWebhooksTabProps {
  overview: BinOverview;
}

interface SecretRevealState {
  destinationName: string;
  secret: string;
  isRotation: boolean;
}

interface ActionFeedback {
  ok: boolean;
  text: string;
}

function formatDigestSchedule(dest: WebhookDestinationView): string {
  const day = WEBHOOK_DAY_OPTIONS.find((d) => d.value === dest.weekly_digest_day)?.shortLabel ?? "Sun";
  const hour =
    WEBHOOK_HOUR_OPTIONS.find((h) => h.value === dest.weekly_digest_hour)?.shortLabel ?? "6:00 PM";
  return `${day} ${hour}`;
}

function formatDeliveryFeedback(
  kind: "test" | "digest",
  res: {
    ok: boolean;
    status?: string;
    http_status?: number;
    duration_ms?: number;
    message?: string;
    error?: string;
  },
): ActionFeedback {
  const label = kind === "test" ? "Test alert" : "Weekly digest";
  if (res.ok) {
    if (res.message) return { ok: true, text: res.message };
    const statusText = res.status || (res.http_status ? `HTTP ${res.http_status}` : "OK");
    const timing = typeof res.duration_ms === "number" && res.duration_ms > 0 ? ` (${res.duration_ms}ms)` : "";
    return { ok: true, text: `${label} delivered — ${statusText}${timing}.` };
  }
  const detail =
    res.error ||
    res.message ||
    (res.status ? `${label} failed (${res.status}).` : res.http_status ? `${label} failed (HTTP ${res.http_status}).` : `${label} delivery failed.`);
  return { ok: false, text: detail };
}

export function BinWebhooksTab({ overview }: BinWebhooksTabProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const canSessionsControl = hasCap("sessions_control");
  const { bin } = overview;
  const isHelper = overview.viewer_role === "helper";
  const readOnly = overview.read_only_profile || isHelper;

  const [view, setView] = useState<BinWebhooksView | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingDest, setEditingDest] = useState<WebhookDestinationView | null>(null);

  const [deleteTarget, setDeleteTarget] = useState<WebhookDestinationView | null>(null);
  const [deleting, setDeleting] = useState(false);

  const [rotateTarget, setRotateTarget] = useState<WebhookDestinationView | null>(null);
  const [rotatingId, setRotatingId] = useState<string | null>(null);

  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [testingId, setTestingId] = useState<string | null>(null);
  const [sendingDigestId, setSendingDigestId] = useState<string | null>(null);

  const [expandedCards, setExpandedCards] = useState<Record<string, boolean>>({});
  const [cardFeedback, setCardFeedback] = useState<Record<string, ActionFeedback>>({});

  const [secretReveal, setSecretReveal] = useState<SecretRevealState | null>(null);
  const [copiedSecret, setCopiedSecret] = useState(false);

  const requestIdRef = useRef(0);

  const load = useCallback(
    async (quiet = false) => {
      const reqId = ++requestIdRef.current;
      if (quiet) setRefreshing(true);
      else setLoading(true);
      setError(null);
      try {
        const res = await api.getBinWebhooks(bin.id);
        if (reqId !== requestIdRef.current) return;
        setView(res);
      } catch (err) {
        if (reqId !== requestIdRef.current) return;
        setError(getErrorMessage(err, "Failed to load Bin alerts & webhooks."));
      } finally {
        if (reqId === requestIdRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [bin.id],
  );

  useEffect(() => {
    setView(null);
    setError(null);
    setDialogOpen(false);
    setEditingDest(null);
    setDeleteTarget(null);
    setRotateTarget(null);
    setExpandedCards({});
    setCardFeedback({});
    setSecretReveal(null);
    setCopiedSecret(false);
    void load(false);
    return () => {
      requestIdRef.current += 1;
    };
  }, [load]);

  const destinations = useMemo(() => view?.destinations ?? [], [view?.destinations]);
  const eventCatalog = useMemo(() => view?.event_catalog ?? [], [view?.event_catalog]);
  const allowInsights = view?.allow_insights ?? Boolean(bin.allow_insights);
  const digest = view?.weekly_digest_preview ?? view?.digest_preview ?? null;

  const eventById = useMemo(() => {
    const map = new Map<string, WebhookEventDescriptor>();
    for (const evt of eventCatalog) {
      map.set(evt.id, evt);
    }
    return map;
  }, [eventCatalog]);

  const activeCount = useMemo(
    () => destinations.filter((d) => d.enabled).length,
    [destinations],
  );

  const atLimit = destinations.length >= MAX_DESTINATIONS;

  function openCreateDialog() {
    setEditingDest(null);
    setDialogOpen(true);
  }

  function openEditDialog(dest: WebhookDestinationView) {
    setEditingDest(dest);
    setDialogOpen(true);
  }

  async function handleDestinationSaved(
    result: WebhookDestinationMutationResult,
    isCreate: boolean,
  ) {
    if (result.signing_secret) {
      setCopiedSecret(false);
      setSecretReveal({
        destinationName: result.destination.name,
        secret: result.signing_secret,
        isRotation: !isCreate,
      });
    }
    await load(true);
  }

  async function handleQuickToggle(dest: WebhookDestinationView, nextEnabled: boolean) {
    setTogglingId(dest.id);
    try {
      await api.updateWebhookDestination(bin.id, dest.id, {
        name: dest.name,
        type: dest.type,
        url: "",
        enabled: nextEnabled,
        events: dest.events ?? [],
        weekly_digest_enabled: dest.weekly_digest_enabled,
        weekly_digest_day: dest.weekly_digest_day,
        weekly_digest_hour: dest.weekly_digest_hour,
        weekly_digest_timezone: dest.weekly_digest_timezone || "UTC",
      });
      toast.success(
        nextEnabled ? `Enabled "${dest.name}".` : `Paused "${dest.name}".`,
      );
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, `Failed to update "${dest.name}".`));
    } finally {
      setTogglingId(null);
    }
  }

  async function handleSendTest(dest: WebhookDestinationView) {
    setTestingId(dest.id);
    try {
      const res = await api.testWebhookDestination(bin.id, dest.id);
      const feedback = formatDeliveryFeedback("test", res);
      setCardFeedback((prev) => ({ ...prev, [dest.id]: feedback }));
      if (feedback.ok) {
        toast.success(feedback.text);
      } else {
        toast.error(feedback.text);
      }
      await load(true);
    } catch (err) {
      const msg = getErrorMessage(err, "Failed to send test webhook.");
      setCardFeedback((prev) => ({ ...prev, [dest.id]: { ok: false, text: msg } }));
      toast.error(msg);
    } finally {
      setTestingId(null);
    }
  }

  async function handleSendDigest(dest: WebhookDestinationView) {
    if (!allowInsights) return;
    setSendingDigestId(dest.id);
    try {
      const res = await api.sendWebhookDestinationDigest(bin.id, dest.id);
      const feedback = formatDeliveryFeedback("digest", res);
      setCardFeedback((prev) => ({ ...prev, [dest.id]: feedback }));
      if (feedback.ok) {
        toast.success(feedback.text);
      } else {
        toast.error(feedback.text);
      }
      await load(true);
    } catch (err) {
      const msg = getErrorMessage(err, "Failed to send Weekly Bin Digest.");
      setCardFeedback((prev) => ({ ...prev, [dest.id]: { ok: false, text: msg } }));
      toast.error(msg);
    } finally {
      setSendingDigestId(null);
    }
  }

  async function executeRotateSecret(dest: WebhookDestinationView) {
    setRotatingId(dest.id);
    try {
      const res = await api.rotateWebhookDestinationSecret(bin.id, dest.id);
      setRotateTarget(null);
      if (res.signing_secret) {
        setCopiedSecret(false);
        setSecretReveal({
          destinationName: res.destination?.name || dest.name,
          secret: res.signing_secret,
          isRotation: dest.has_signing_secret,
        });
      }
      toast.success(
        dest.has_signing_secret
          ? `Rotated HMAC signing secret for "${dest.name}".`
          : `Generated HMAC signing secret for "${dest.name}".`,
      );
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to rotate signing secret."));
    } finally {
      setRotatingId(null);
    }
  }

  function handleRotateClick(dest: WebhookDestinationView) {
    if (dest.has_signing_secret) {
      setRotateTarget(dest);
    } else {
      void executeRotateSecret(dest);
    }
  }

  async function handleConfirmDelete() {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await api.deleteWebhookDestination(bin.id, deleteTarget.id);
      toast.success(`Deleted webhook destination "${deleteTarget.name}".`);
      setDeleteTarget(null);
      await load(true);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to delete webhook destination."));
    } finally {
      setDeleting(false);
    }
  }

  async function handleCopySecret() {
    if (!secretReveal?.secret) return;
    try {
      await navigator.clipboard.writeText(secretReveal.secret);
      setCopiedSecret(true);
      toast.success("Copied signing secret to clipboard.");
    } catch {
      toast.error("Could not access clipboard.");
    }
  }

  if (loading && !view) {
    return <LoadingView label="Loading alerts & webhooks..." />;
  }

  const topTitles = digest?.top_titles ?? [];
  const killedStreamsCount = digest?.killed_streams_count ?? 0;

  return (
    <div className="space-y-6">
      <PageHeader
        eyebrow={
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="secondary">{bin.name}</Badge>
            <Badge variant={activeCount > 0 ? "success" : "outline"} className="tabular-nums">
              {destinations.length === 0
                ? "No Destinations"
                : `${activeCount} of ${destinations.length} Active`}
            </Badge>
            <Badge variant="outline" className="tabular-nums">
              {destinations.length} / {MAX_DESTINATIONS} Destinations
            </Badge>
          </div>
        }
        title={`${terms.broadcast} & Webhooks`}
        subtitle={`Route real-time ${terms.group_singular} events and weekly digests across dedicated Discord or Generic HMAC-SHA256 webhook destinations.`}
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="outline" onClick={() => void load(true)} disabled={refreshing}>
              <RefreshCw className={`h-4 w-4 ${refreshing ? "animate-spin" : ""}`} />
              Refresh
            </Button>
            {!readOnly && (
              <Button
                onClick={openCreateDialog}
                disabled={atLimit}
                title={
                  atLimit
                    ? `Maximum of ${MAX_DESTINATIONS} webhook destinations per Bin reached.`
                    : undefined
                }
              >
                <Plus className="h-4 w-4" />
                Add Destination
              </Button>
            )}
          </div>
        }
      />

      {error && <ErrorBanner message={error} onRetry={() => void load(false)} />}

      {!canSessionsControl && (
        <div
          role="status"
          className="border-warning/35 bg-warning/10 text-warning-label flex items-start gap-2.5 rounded-xl border px-4 py-3 text-xs"
        >
          <Info className="mt-0.5 h-4 w-4 shrink-0" />
          <p className="leading-relaxed">
            <strong>{terms.broadcast} live broadcasts unavailable:</strong> Sending live on-screen{" "}
            {terms.broadcast} notices to active viewers requires the{" "}
            <code className="font-mono">admin:sessions:control</code> API key scope. Outbound
            webhooks below remain fully available.
          </p>
        </div>
      )}

      {/* Silo-Native Providers Info Note */}
      <div className="border-border/80 bg-surface/50 flex items-start gap-2.5 rounded-xl border px-4 py-3 text-xs">
        <Info className="text-info-label mt-0.5 h-4 w-4 shrink-0" />
        <p className="text-muted-foreground leading-relaxed">
          <strong className="text-foreground">Silo-Native Providers:</strong> Silo Bins uses
          Silo&apos;s built-in <strong className="text-foreground">Discord Webhook</strong> and{" "}
          <strong className="text-foreground">Generic Webhook (HMAC-SHA256)</strong> providers —
          matching Silo&apos;s Server Notification Channels. Add up to {MAX_DESTINATIONS}{" "}
          destinations per Bin to route different event categories to separate channels or
          automation receivers.
        </p>
      </div>

      {/* Destinations Card List */}
      <section className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Webhook className="text-muted-foreground h-4 w-4" />
            <h2 className="text-sm font-semibold">Webhook Destinations</h2>
          </div>
          {atLimit && (
            <span className="text-muted-foreground text-xs">
              Limit reached ({MAX_DESTINATIONS} destinations per Bin)
            </span>
          )}
        </div>

        {destinations.length === 0 ? (
          <EmptyPanel
            icon={Webhook}
            title="No webhook destinations configured yet"
            description="Route different Bin events to separate destinations — for example, send media requests and weekly digests to a group Discord channel, while routing urgent schedule stops and sharing alerts to a separate Discord channel or Generic HMAC webhook."
            action={
              !readOnly ? (
                <Button onClick={openCreateDialog}>
                  <Plus className="h-4 w-4" />
                  Add Destination
                </Button>
              ) : undefined
            }
          />
        ) : (
          <div className="space-y-3">
            {destinations.map((dest) => {
              const events = dest.events ?? [];
              const eventLabels = events.map((id) => eventById.get(id)?.label ?? id);
              const isExpanded = Boolean(expandedCards[dest.id]);
              const visibleLabels = isExpanded
                ? eventLabels
                : eventLabels.slice(0, COLLAPSED_EVENT_LIMIT);
              const hiddenCount = Math.max(0, eventLabels.length - COLLAPSED_EVENT_LIMIT);
              const feedback = cardFeedback[dest.id];
              const isTesting = testingId === dest.id;
              const isSendingDigest = sendingDigestId === dest.id;
              const isRotating = rotatingId === dest.id;
              const isToggling = togglingId === dest.id;
              const hasFailure =
                dest.consecutive_failures > 0 ||
                Boolean(dest.last_error) ||
                Boolean(
                  dest.last_status &&
                    (dest.last_status.toLowerCase().includes("error") ||
                      dest.last_status.toLowerCase().includes("fail")),
                );

              return (
                <Card key={dest.id} className="gap-0 py-0">
                  <CardContent className="space-y-3.5 p-4 sm:p-5">
                    {/* Top Row: Left-aligned Enabled Switch + Name + Badges */}
                    <div className="flex flex-wrap items-center gap-2">
                      <Switch
                        checked={dest.enabled}
                        disabled={readOnly || isToggling}
                        aria-label={`Enable ${dest.name}`}
                        onCheckedChange={(checked) => void handleQuickToggle(dest, checked)}
                        className="shrink-0"
                      />

                      <span className="text-sm font-semibold">{dest.name}</span>

                      <Badge variant={dest.type === "discord" ? "info" : "secondary"}>
                        {dest.type === "discord" ? (
                          <>
                            <MessageSquare className="h-3 w-3" />
                            Discord
                          </>
                        ) : (
                          <>
                            <Webhook className="h-3 w-3" />
                            Generic Webhook
                          </>
                        )}
                      </Badge>

                      {dest.url_host && (
                        <Badge
                          variant="outline"
                          className="font-mono text-[0.7rem] font-normal"
                          title={`Destination host: ${dest.url_host}`}
                        >
                          <Globe className="h-3 w-3" />
                          {dest.url_host}
                        </Badge>
                      )}

                      {dest.has_signing_secret && (
                        <Badge
                          variant="success"
                          title="Signed with X-Silo-Signature: sha256=..."
                        >
                          <ShieldCheck className="h-3 w-3" />
                          HMAC Signed
                        </Badge>
                      )}

                      {dest.weekly_digest_enabled && (
                        <Badge
                          variant="outline"
                          title={`Weekly Bin Digest schedule (${dest.weekly_digest_timezone || "UTC"})`}
                        >
                          <Sparkles className="text-primary h-3 w-3" />
                          Weekly Digest · {formatDigestSchedule(dest)}
                        </Badge>
                      )}

                      {dest.consecutive_failures > 0 && (
                        <Badge variant="dangerSoft" className="tabular-nums">
                          <AlertTriangle className="h-3 w-3" />
                          {dest.consecutive_failures} failure
                          {dest.consecutive_failures === 1 ? "" : "s"}
                        </Badge>
                      )}

                      {!dest.enabled && (
                        <Badge variant="outline" className="text-muted-foreground">
                          Paused
                        </Badge>
                      )}
                    </div>

                    {/* Subscribed Events */}
                    <div className="flex flex-wrap items-center gap-1.5 text-xs">
                      {eventLabels.length > 0 ? (
                        <>
                          <span className="text-muted-foreground me-0.5 font-medium tabular-nums">
                            {eventLabels.length} event{eventLabels.length === 1 ? "" : "s"}:
                          </span>
                          {visibleLabels.map((label, idx) => (
                            <Badge
                              key={`${dest.id}-evt-${events[idx]}`}
                              variant="secondary"
                              className="bg-secondary/70 font-normal"
                            >
                              {label}
                            </Badge>
                          ))}
                          {hiddenCount > 0 && (
                            <button
                              type="button"
                              onClick={() =>
                                setExpandedCards((prev) => ({
                                  ...prev,
                                  [dest.id]: !prev[dest.id],
                                }))
                              }
                              title={
                                isExpanded
                                  ? "Show fewer events"
                                  : eventLabels.slice(COLLAPSED_EVENT_LIMIT).join(", ")
                              }
                              className="text-primary hover:bg-accent rounded-md px-1.5 py-0.5 text-xs font-medium transition-colors"
                            >
                              {isExpanded ? "Show less" : `+${hiddenCount} more`}
                            </button>
                          )}
                        </>
                      ) : (
                        <span className="text-muted-foreground">
                          {dest.weekly_digest_enabled
                            ? "No real-time events subscribed · Weekly Bin Digest only"
                            : "No real-time events subscribed"}
                        </span>
                      )}
                    </div>

                    {/* Last Delivery Status / Error Line */}
                    {(dest.last_sent_at ||
                      dest.last_status ||
                      dest.last_error ||
                      dest.last_digest_sent_at) && (
                      <div className="border-border/60 bg-surface/40 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs">
                        <div className="flex min-w-0 items-start gap-2">
                          {hasFailure ? (
                            <AlertTriangle className="text-destructive-label mt-0.5 h-3.5 w-3.5 shrink-0" />
                          ) : (
                            <CheckCircle2 className="text-success-label mt-0.5 h-3.5 w-3.5 shrink-0" />
                          )}
                          <div className="min-w-0 space-y-0.5">
                            <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
                              <span className="text-muted-foreground">Last delivery:</span>
                              <span
                                className={
                                  hasFailure
                                    ? "text-destructive-label font-medium"
                                    : "font-medium"
                                }
                              >
                                {dest.last_status || (dest.last_error ? "Failed" : "OK")}
                              </span>
                              {dest.last_sent_at && (
                                <span
                                  className="text-muted-foreground tabular-nums"
                                  title={formatDateTime(dest.last_sent_at)}
                                >
                                  · {formatRelativeTime(dest.last_sent_at)}
                                </span>
                              )}
                            </div>
                            {dest.last_error && (
                              <p className="text-destructive-label break-words text-[0.72rem]">
                                {dest.last_error}
                              </p>
                            )}
                          </div>
                        </div>

                        {dest.last_digest_sent_at && (
                          <span
                            className="text-muted-foreground shrink-0 text-[0.72rem] tabular-nums"
                            title={formatDateTime(dest.last_digest_sent_at)}
                          >
                            Last digest {formatRelativeTime(dest.last_digest_sent_at)}
                          </span>
                        )}
                      </div>
                    )}

                    {/* Inline Test / Digest Action Feedback */}
                    {feedback && (
                      <div
                        className={`flex items-center gap-1.5 text-xs ${
                          feedback.ok ? "text-success-label" : "text-destructive-label"
                        }`}
                      >
                        {feedback.ok ? (
                          <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
                        ) : (
                          <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                        )}
                        <span>{feedback.text}</span>
                      </div>
                    )}

                    {/* Action Buttons */}
                    {!readOnly && (
                      <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={isTesting}
                          onClick={() => void handleSendTest(dest)}
                        >
                          {isTesting ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <Send className="h-3.5 w-3.5" />
                          )}
                          {isTesting ? "Sending..." : "Send Test"}
                        </Button>

                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          disabled={!allowInsights || isSendingDigest}
                          title={
                            !allowInsights
                              ? "Bin Insights must be enabled by the server owner to send Weekly Bin Digests."
                              : undefined
                          }
                          onClick={() => void handleSendDigest(dest)}
                        >
                          {isSendingDigest ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <Sparkles className="h-3.5 w-3.5" />
                          )}
                          {isSendingDigest ? "Sending..." : "Send Digest"}
                        </Button>

                        {dest.type === "generic" && (
                          <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            disabled={isRotating}
                            onClick={() => handleRotateClick(dest)}
                          >
                            {isRotating ? (
                              <Loader2 className="h-3.5 w-3.5 animate-spin" />
                            ) : (
                              <KeyRound className="h-3.5 w-3.5" />
                            )}
                            Rotate Secret
                          </Button>
                        )}

                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          onClick={() => openEditDialog(dest)}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                          Edit
                        </Button>

                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          className="text-destructive-label hover:text-destructive-label"
                          onClick={() => setDeleteTarget(dest)}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          Delete
                        </Button>
                      </div>
                    )}
                  </CardContent>
                </Card>
              );
            })}
          </div>
        )}
      </section>

      {/* Weekly Bin Digest Preview Card (only when allow_insights and preview available) */}
      {allowInsights && digest && (
        <Card>
          <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
            <div>
              <CardTitle className="flex items-center gap-2">
                <Sparkles className="text-primary h-4 w-4" />
                Weekly Bin Digest Preview
              </CardTitle>
              <CardDescription>
                Live snapshot of the weekly digest sent to destinations with Weekly Bin Digest
                enabled.
              </CardDescription>
            </div>
            {digest.range_label && (
              <Badge variant="outline" className="shrink-0">
                {digest.range_label}
              </Badge>
            )}
          </CardHeader>

          <CardContent className="space-y-4">
            {/* Key Metrics Grid */}
            <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
              <div className="border-border bg-surface/60 rounded-xl border p-3">
                <div className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] uppercase">
                  <Clock className="h-3 w-3" />
                  Watch Time
                </div>
                <div className="mt-1 text-lg font-bold tabular-nums">
                  {formatMinutes(digest.total_watch_minutes)}
                </div>
                <div className="text-muted-foreground text-[0.7rem] tabular-nums">
                  {digest.active_viewers} active viewer{digest.active_viewers === 1 ? "" : "s"}
                </div>
              </div>

              <div className="border-border bg-surface/60 rounded-xl border p-3">
                <div className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] uppercase">
                  <Play className="h-3 w-3" />
                  Streams
                </div>
                <div className="mt-1 text-lg font-bold tabular-nums">
                  {digest.total_sessions}
                </div>
                <div className="text-muted-foreground text-[0.7rem] tabular-nums">
                  Peak {digest.peak_concurrent} concurrent
                </div>
              </div>

              <div className="border-border bg-surface/60 rounded-xl border p-3">
                <div className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] uppercase">
                  <Zap className="h-3 w-3" />
                  Direct Play %
                </div>
                <div className="mt-1 text-lg font-bold tabular-nums">
                  {digest.total_sessions > 0
                    ? `${Math.round(digest.direct_play_percent)}%`
                    : "—"}
                </div>
                <div className="text-muted-foreground text-[0.7rem]">
                  Stream efficiency
                </div>
              </div>

              <div className="border-border bg-surface/60 rounded-xl border p-3">
                <div className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] uppercase">
                  <Crown className="h-3 w-3" />
                  Top Viewer
                </div>
                <div className="mt-1 truncate text-sm font-bold" title={digest.top_viewer_name || undefined}>
                  {digest.top_viewer_name || "—"}
                </div>
                {digest.top_viewer_name && (
                  <div className="text-muted-foreground text-[0.7rem] tabular-nums">
                    {formatMinutes(digest.top_viewer_minutes)}
                  </div>
                )}
              </div>

              <div className="border-border bg-surface/60 rounded-xl border p-3 sm:col-span-2 lg:col-span-1">
                <div className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] uppercase">
                  <Flame className="h-3 w-3" />
                  Top Binge
                </div>
                <div
                  className="mt-1 line-clamp-2 text-xs font-semibold leading-snug"
                  title={digest.top_binge_summary || undefined}
                >
                  {digest.top_binge_summary?.trim() || "—"}
                </div>
              </div>
            </div>

            {/* Operational Badges */}
            <div className="flex flex-wrap gap-2">
              <Badge variant="outline" className="tabular-nums">
                <Timer className="h-3 w-3" />
                {digest.active_passes_count} active pass
                {digest.active_passes_count === 1 ? "" : "es"}
              </Badge>
              <Badge
                variant={digest.transcode_tips_count > 0 ? "warning" : "outline"}
                className="tabular-nums"
              >
                <Activity className="h-3 w-3" />
                {digest.transcode_tips_count} transcode tip
                {digest.transcode_tips_count === 1 ? "" : "s"}
              </Badge>
              <Badge
                variant={digest.sharing_alerts_count > 0 ? "dangerSoft" : "outline"}
                className="tabular-nums"
              >
                <AlertTriangle className="h-3 w-3" />
                {digest.sharing_alerts_count} sharing alert
                {digest.sharing_alerts_count === 1 ? "" : "s"}
              </Badge>
              <Badge
                variant={killedStreamsCount > 0 ? "warning" : "outline"}
                className="tabular-nums"
              >
                <OctagonX className="h-3 w-3" />
                {killedStreamsCount} killed stream
                {killedStreamsCount === 1 ? "" : "s"}
              </Badge>
            </div>

            {/* Top Titles + Message Preview */}
            <div className="grid gap-4 lg:grid-cols-12">
              {topTitles.length > 0 && (
                <div
                  className={`border-border bg-surface/50 space-y-2 rounded-xl border p-3.5 ${
                    digest.summary_text ? "lg:col-span-5" : "lg:col-span-12"
                  }`}
                >
                  <div className="text-muted-foreground flex items-center gap-1.5 text-[0.6875rem] font-semibold tracking-wider uppercase">
                    <Film className="h-3.5 w-3.5" />
                    Top Titles
                  </div>
                  <ol className="space-y-1.5 text-xs">
                    {topTitles.slice(0, 5).map((title, i) => (
                      <li key={`${title}-${i}`} className="flex items-center gap-2">
                        <span className="bg-secondary text-muted-foreground flex h-4 w-4 shrink-0 items-center justify-center rounded text-[0.625rem] font-semibold tabular-nums">
                          {i + 1}
                        </span>
                        <span className="truncate font-medium">{title}</span>
                      </li>
                    ))}
                  </ol>
                </div>
              )}

              {digest.summary_text && (
                <div
                  className={`space-y-1.5 ${
                    topTitles.length > 0 ? "lg:col-span-7" : "lg:col-span-12"
                  }`}
                >
                  <div className="text-muted-foreground text-[0.6875rem] font-semibold tracking-wider uppercase">
                    Formatted Message Preview
                  </div>
                  <pre className="border-border bg-background/80 text-muted-foreground overlay-scroll max-h-48 overflow-y-auto rounded-lg border p-3 font-mono text-[0.72rem] leading-relaxed whitespace-pre-wrap">
                    {digest.summary_text}
                  </pre>
                </div>
              )}
            </div>
          </CardContent>
        </Card>
      )}

      {/* Add / Edit Destination Dialog */}
      <WebhookDestinationDialog
        open={dialogOpen}
        onOpenChange={(open) => {
          setDialogOpen(open);
          if (!open) setEditingDest(null);
        }}
        binId={bin.id}
        binName={bin.name}
        editing={editingDest}
        eventCatalog={eventCatalog}
        allowInsights={allowInsights}
        onSaved={handleDestinationSaved}
      />

      {/* One-Time HMAC Signing Secret Modal */}
      <Dialog
        open={secretReveal !== null}
        onOpenChange={(open) => {
          if (!open) {
            setSecretReveal(null);
            setCopiedSecret(false);
          }
        }}
      >
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <KeyRound className="text-primary h-5 w-5 shrink-0" />
              {secretReveal?.isRotation
                ? "New HMAC-SHA256 Signing Secret"
                : "HMAC-SHA256 Signing Secret"}
            </DialogTitle>
            <DialogDescription>
              Signing secret for <strong>{secretReveal?.destinationName}</strong>. Copy and store it
              securely in your webhook receiver now.
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-3">
            <div className="border-warning/30 bg-warning/10 text-warning-label flex items-start gap-2 rounded-lg border px-3 py-2.5 text-xs">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
              <span>
                This signing secret is displayed <strong>once only</strong> and will not be shown
                again. If you lose it, use <strong>Rotate Secret</strong> on the destination card to
                generate a new one.
              </span>
            </div>

            <div className="border-border bg-surface flex items-center gap-2 rounded-lg border p-3">
              <code className="min-w-0 flex-1 font-mono text-xs break-all select-all">
                {secretReveal?.secret}
              </code>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="shrink-0"
                onClick={() => void handleCopySecret()}
              >
                {copiedSecret ? (
                  <>
                    <Check className="h-3.5 w-3.5" />
                    Copied
                  </>
                ) : (
                  <>
                    <Copy className="h-3.5 w-3.5" />
                    Copy
                  </>
                )}
              </Button>
            </div>

            <p className="text-muted-foreground text-xs leading-relaxed">
              Every POST delivery includes an{" "}
              <code className="bg-secondary rounded px-1 py-0.5 font-mono text-[0.7rem]">
                X-Silo-Signature: sha256=&lt;hex&gt;
              </code>{" "}
              header computed as the lowercase hex HMAC-SHA256 of the raw JSON request body using
              this secret.
            </p>
          </div>

          <DialogFooter>
            <Button
              type="button"
              onClick={() => {
                setSecretReveal(null);
                setCopiedSecret(false);
              }}
            >
              I&apos;ve Saved This Secret
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* Confirm Rotate Active Secret */}
      <ConfirmActionDialog
        open={rotateTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRotateTarget(null);
        }}
        title={
          rotateTarget
            ? `Rotate signing secret for "${rotateTarget.name}"?`
            : "Rotate signing secret?"
        }
        description="Rotating generates a brand-new HMAC-SHA256 signing secret and immediately invalidates the current one. Update your receiver with the new secret right away so signature verification continues to pass."
        confirmLabel="Rotate Secret"
        destructive={false}
        busy={rotatingId !== null}
        onConfirm={() => {
          if (rotateTarget) {
            return executeRotateSecret(rotateTarget);
          }
        }}
      />

      {/* Confirm Delete Destination */}
      <ConfirmActionDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title={
          deleteTarget
            ? `Delete destination "${deleteTarget.name}"?`
            : "Delete webhook destination?"
        }
        description="This permanently removes the destination, its saved webhook URL, event subscriptions, and any HMAC signing secret. Alerts will no longer be delivered to this endpoint."
        confirmLabel="Delete Destination"
        destructive
        busy={deleting}
        onConfirm={handleConfirmDelete}
      />
    </div>
  );
}
