import {
  Activity,
  Bell,
  Check,
  Clock,
  Globe,
  Inbox,
  KeyRound,
  LayoutGrid,
  Loader2,
  Lock,
  MessageSquare,
  ShieldCheck,
  Sparkles,
  Users,
  Webhook,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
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
import { WizardFooter, WizardStepper, type WizardStepDef } from "@/components/ui/wizard";
import { detectBrowserTimezone } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type {
  WebhookDestinationInput,
  WebhookDestinationMutationResult,
  WebhookDestinationType,
  WebhookDestinationView,
  WebhookEventDescriptor,
} from "@/types";

export const WEBHOOK_DAY_OPTIONS: ReadonlyArray<{
  value: number;
  label: string;
  shortLabel: string;
}> = [
  { value: 0, label: "Sunday", shortLabel: "Sun" },
  { value: 1, label: "Monday", shortLabel: "Mon" },
  { value: 2, label: "Tuesday", shortLabel: "Tue" },
  { value: 3, label: "Wednesday", shortLabel: "Wed" },
  { value: 4, label: "Thursday", shortLabel: "Thu" },
  { value: 5, label: "Friday", shortLabel: "Fri" },
  { value: 6, label: "Saturday", shortLabel: "Sat" },
];

export const WEBHOOK_HOUR_OPTIONS: ReadonlyArray<{
  value: number;
  label: string;
  shortLabel: string;
}> = Array.from({ length: 24 }, (_, h) => {
  const suffix = h >= 12 ? "PM" : "AM";
  const h12 = h % 12 === 0 ? 12 : h % 12;
  return {
    value: h,
    label: `${String(h).padStart(2, "0")}:00 (${h12} ${suffix})`,
    shortLabel: `${h12}:00 ${suffix}`,
  };
});

const WEBHOOK_WIZARD_STEPS: ReadonlyArray<WizardStepDef> = [
  {
    id: "provider-endpoint",
    title: "Provider & Endpoint",
    subtitle: "Choose a Silo-native destination and enter its webhook URL.",
  },
  {
    id: "alerts-to-route",
    title: "Alerts to Route",
    subtitle: "Pick which real-time Bin events notify this destination.",
  },
  {
    id: "digest-save",
    title: "Weekly Digest & Save",
    subtitle: "Optionally schedule a Weekly Bin Digest and review your route.",
  },
];

const CANONICAL_GROUP_ORDER = [
  "requests",
  "time_controls",
  "pool_insights",
  "members_passes",
  "home_collections",
] as const;

function groupIcon(group: string) {
  switch (group) {
    case "requests":
      return Inbox;
    case "time_controls":
      return Clock;
    case "pool_insights":
      return Activity;
    case "members_passes":
      return Users;
    case "home_collections":
      return LayoutGrid;
    default:
      return Bell;
  }
}

function isDiscordWebhookUrl(raw: string): boolean {
  const lower = raw.trim().toLowerCase();
  return (
    lower.includes("discord.com/api/webhooks") ||
    lower.includes("discordapp.com/api/webhooks")
  );
}

function parseWebhookUrl(raw: string): URL | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  try {
    const parsed = new URL(trimmed);
    if ((parsed.protocol !== "https:" && parsed.protocol !== "http:") || !parsed.hostname) {
      return null;
    }
    return parsed;
  } catch {
    return null;
  }
}

interface EventGroupBucket {
  key: string;
  label: string;
  events: WebhookEventDescriptor[];
}

interface WebhookDestinationDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  binId: string;
  binName: string;
  editing: WebhookDestinationView | null;
  eventCatalog: WebhookEventDescriptor[];
  allowInsights: boolean;
  onSaved: (
    result: WebhookDestinationMutationResult,
    isCreate: boolean,
  ) => Promise<void> | void;
}

export function WebhookDestinationDialog({
  open,
  onOpenChange,
  binId,
  binName,
  editing,
  eventCatalog,
  allowInsights,
  onSaved,
}: WebhookDestinationDialogProps) {
  const { terms } = useTerms();
  const alertPresets = useMemo<
    ReadonlyArray<{
      id: string;
      label: string;
      eventIds: ReadonlyArray<string>;
    }>
  >(
    () => [
      {
        id: "parents_bedtime",
        label: terms.schedules,
        eventIds: ["time_stop", "time_warning", "time_bank", "member_ask", "timed_pass"],
      },
      {
        id: "requests_asks",
        label: "Requests & Asks",
        eventIds: ["new_request", "request_auto_moderated", "member_ask"],
      },
      {
        id: "ops_security",
        label: "Ops & Security",
        eventIds: [
          "device_new_login",
          "pool_saturated",
          "sharing_alert",
          "stream_stopped",
          "member_lifecycle",
        ],
      },
    ],
    [terms.schedules],
  );
  const fallbackGroupLabels = useMemo<Record<string, string>>(
    () => ({
      requests: "Requests & Moderation",
      time_controls: `${terms.schedules} & Playback`,
      pool_insights: `${terms.capacity} & ${terms.insights}`,
      members_passes: `Members, Invites & ${terms.pass_plural}`,
      home_collections: `Home Screen & ${terms.collection_plural}`,
    }),
    [terms.capacity, terms.collection_plural, terms.insights, terms.pass_plural, terms.schedules],
  );
  const isEdit = Boolean(editing);
  const prevOpenRef = useRef(false);
  const bodyRef = useRef<HTMLDivElement | null>(null);

  const [currentStep, setCurrentStep] = useState(0);
  const [maxReachedStep, setMaxReachedStep] = useState(0);

  const [type, setType] = useState<WebhookDestinationType>("discord");
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [generateSigningSecret, setGenerateSigningSecret] = useState(true);
  const [selectedEvents, setSelectedEvents] = useState<string[]>([]);
  const [weeklyDigestEnabled, setWeeklyDigestEnabled] = useState(false);
  const [weeklyDigestDay, setWeeklyDigestDay] = useState(0);
  const [weeklyDigestHour, setWeeklyDigestHour] = useState(18);
  const [weeklyDigestTimezone, setWeeklyDigestTimezone] = useState(detectBrowserTimezone);
  const [saving, setSaving] = useState(false);

  // Gate form reset strictly on open: false -> true so background refreshes never clobber edits.
  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    prevOpenRef.current = open;
    if (!open || wasOpen) return;

    setCurrentStep(0);
    setMaxReachedStep(0);

    if (editing) {
      setType(editing.type === "generic" ? "generic" : "discord");
      setName(editing.name ?? "");
      setUrl("");
      setEnabled(Boolean(editing.enabled));
      setGenerateSigningSecret(false);
      setSelectedEvents([...(editing.events ?? [])]);
      setWeeklyDigestEnabled(Boolean(editing.weekly_digest_enabled));
      setWeeklyDigestDay(
        typeof editing.weekly_digest_day === "number" &&
          editing.weekly_digest_day >= 0 &&
          editing.weekly_digest_day <= 6
          ? editing.weekly_digest_day
          : 0,
      );
      setWeeklyDigestHour(
        typeof editing.weekly_digest_hour === "number" &&
          editing.weekly_digest_hour >= 0 &&
          editing.weekly_digest_hour <= 23
          ? editing.weekly_digest_hour
          : 18,
      );
      setWeeklyDigestTimezone(
        editing.weekly_digest_timezone?.trim() || detectBrowserTimezone(),
      );
    } else {
      setType("discord");
      setName("");
      setUrl("");
      setEnabled(true);
      setGenerateSigningSecret(true);
      setSelectedEvents([]);
      setWeeklyDigestEnabled(false);
      setWeeklyDigestDay(0);
      setWeeklyDigestHour(18);
      setWeeklyDigestTimezone(detectBrowserTimezone());
    }
  }, [open, editing]);

  useEffect(() => {
    bodyRef.current?.scrollTo({ top: 0 });
  }, [currentStep]);

  const groupedEvents = useMemo<EventGroupBucket[]>(() => {
    const byGroup = new Map<string, EventGroupBucket>();
    for (const evt of eventCatalog) {
      const key = evt.group || "other";
      const existing = byGroup.get(key);
      if (existing) {
        existing.events.push(evt);
      } else {
        byGroup.set(key, {
          key,
          label: evt.group_label?.trim() || fallbackGroupLabels[key] || key,
          events: [evt],
        });
      }
    }

    const ordered: EventGroupBucket[] = [];
    for (const key of CANONICAL_GROUP_ORDER) {
      const bucket = byGroup.get(key);
      if (bucket && bucket.events.length > 0) {
        ordered.push(bucket);
        byGroup.delete(key);
      }
    }
    for (const bucket of byGroup.values()) {
      if (bucket.events.length > 0) {
        ordered.push(bucket);
      }
    }
    return ordered;
  }, [eventCatalog, fallbackGroupLabels]);

  const selectedSet = useMemo(() => new Set(selectedEvents), [selectedEvents]);

  const selectableCatalogIds = useMemo(
    () =>
      eventCatalog
        .filter((evt) => !evt.requires_insights || allowInsights)
        .map((evt) => evt.id),
    [eventCatalog, allowInsights],
  );

  const selectableCatalogSet = useMemo(
    () => new Set(selectableCatalogIds),
    [selectableCatalogIds],
  );

  const eventLabelMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const evt of eventCatalog) {
      map.set(evt.id, evt.label);
    }
    return map;
  }, [eventCatalog]);

  const parsedUrl = useMemo(() => parseWebhookUrl(url), [url]);
  const urlValidForStep1 = isEdit ? url.trim() === "" || parsedUrl !== null : parsedUrl !== null;
  const step1Valid = name.trim().length > 0 && urlValidForStep1;

  const allSelectableSelected =
    selectableCatalogIds.length > 0 &&
    selectableCatalogIds.every((id) => selectedSet.has(id));

  function toggleEvent(evt: WebhookEventDescriptor, checked: boolean) {
    if (evt.requires_insights && !allowInsights && checked) return;
    setSelectedEvents((prev) => {
      if (checked) {
        return prev.includes(evt.id) ? prev : [...prev, evt.id];
      }
      return prev.filter((id) => id !== evt.id);
    });
  }

  function togglePreset(eventIds: ReadonlyArray<string>) {
    const eligible = eventIds.filter((id) => selectableCatalogSet.has(id));
    if (eligible.length === 0) return;
    const allActive = eligible.every((id) => selectedSet.has(id));
    setSelectedEvents((prev) => {
      if (allActive) {
        const removeSet = new Set(eligible);
        return prev.filter((id) => !removeSet.has(id));
      }
      const next = new Set(prev);
      for (const id of eligible) next.add(id);
      return Array.from(next);
    });
  }

  function selectAllInGroup(bucket: EventGroupBucket) {
    const allowedIds = bucket.events
      .filter((evt) => !evt.requires_insights || allowInsights)
      .map((evt) => evt.id);
    if (allowedIds.length === 0) return;
    setSelectedEvents((prev) => {
      const next = new Set(prev);
      for (const id of allowedIds) next.add(id);
      return Array.from(next);
    });
  }

  function clearGroup(bucket: EventGroupBucket) {
    const removeIds = new Set(bucket.events.map((evt) => evt.id));
    setSelectedEvents((prev) => prev.filter((id) => !removeIds.has(id)));
  }

  function selectAllEvents() {
    setSelectedEvents((prev) => {
      const next = new Set(prev);
      for (const id of selectableCatalogIds) next.add(id);
      return Array.from(next);
    });
  }

  function clearAllEvents() {
    setSelectedEvents([]);
  }

  function validateStep(stepIndex: number): boolean {
    if (stepIndex === 0) {
      const cleanName = name.trim();
      const cleanUrl = url.trim();
      if (!cleanName) {
        toast.error("Enter a name for this webhook destination.");
        return false;
      }
      if (!editing && !cleanUrl) {
        toast.error("Enter a webhook URL.");
        return false;
      }
      if (cleanUrl && !parseWebhookUrl(cleanUrl)) {
        toast.error("Enter a valid https:// (or http://) webhook URL.");
        return false;
      }
      return true;
    }
    return true;
  }

  function handleNext() {
    if (!validateStep(currentStep)) return;
    const next = Math.min(currentStep + 1, WEBHOOK_WIZARD_STEPS.length - 1);
    setCurrentStep(next);
    setMaxReachedStep((prev) => Math.max(prev, next));
  }

  function handleBack() {
    setCurrentStep((prev) => Math.max(0, prev - 1));
  }

  function handleSelectStep(targetStep: number) {
    if (targetStep === currentStep) return;
    if (isEdit || targetStep < currentStep) {
      setCurrentStep(targetStep);
      return;
    }
    for (let i = currentStep; i < targetStep; i++) {
      if (!validateStep(i)) return;
    }
    setCurrentStep(targetStep);
  }

  async function submitForm() {
    if (!validateStep(0)) {
      setCurrentStep(0);
      return;
    }

    const cleanName = name.trim();
    const cleanUrl = url.trim();

    const payload: WebhookDestinationInput = {
      name: cleanName,
      type,
      url: cleanUrl,
      enabled,
      events: selectedEvents,
      ...(editing
        ? {}
        : {
            generate_signing_secret: type === "generic" ? generateSigningSecret : false,
          }),
      weekly_digest_enabled: allowInsights ? weeklyDigestEnabled : false,
      weekly_digest_day: weeklyDigestDay,
      weekly_digest_hour: weeklyDigestHour,
      weekly_digest_timezone: weeklyDigestTimezone.trim() || "UTC",
    };

    setSaving(true);
    try {
      const result = editing
        ? await api.updateWebhookDestination(binId, editing.id, payload)
        : await api.createWebhookDestination(binId, payload);
      toast.success(
        editing
          ? `Updated webhook destination "${cleanName}".`
          : `Added webhook destination "${cleanName}".`,
      );
      onOpenChange(false);
      await onSaved(result, !editing);
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save webhook destination."));
    } finally {
      setSaving(false);
    }
  }

  function handleFormSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (currentStep < WEBHOOK_WIZARD_STEPS.length - 1) {
      handleNext();
      return;
    }
    void submitForm();
  }

  const looksLikeDiscordOnGeneric = type === "generic" && isDiscordWebhookUrl(url);
  const urlEditPlaceholder = editing?.url_host
    ? `Leave blank to keep saved URL (host: ${editing.url_host})`
    : "Leave blank to keep saved URL";
  const urlCreatePlaceholder =
    type === "discord"
      ? "https://discord.com/api/webhooks/..."
      : "https://hooks.example.com/silo-bins";

  const previewHost = parsedUrl?.host || (isEdit ? editing?.url_host || "" : "");
  const digestDayLabel =
    WEBHOOK_DAY_OPTIONS.find((d) => d.value === weeklyDigestDay)?.label ?? "Sunday";
  const digestHourLabel =
    WEBHOOK_HOUR_OPTIONS.find((h) => h.value === weeklyDigestHour)?.shortLabel ?? "6:00 PM";
  const canAdvanceCurrent = currentStep === 0 ? step1Valid : step1Valid;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[90vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl">
        <div className="border-border bg-card/50 shrink-0 border-b px-6 pt-5 pb-4">
          <DialogHeader className="mb-3.5 text-start">
            <DialogTitle className="flex items-center gap-2 text-base font-semibold">
              <Webhook className="text-primary h-4.5 w-4.5 shrink-0" />
              {editing ? `Edit Destination — ${editing.name}` : "Add Alert Destination"}
            </DialogTitle>
            <DialogDescription className="sr-only">
              Configure a Discord or Generic HMAC-SHA256 webhook destination for {binName}.
            </DialogDescription>
          </DialogHeader>
          <WizardStepper
            steps={WEBHOOK_WIZARD_STEPS}
            currentStep={currentStep}
            allowJumpAll={isEdit}
            maxReachedStep={maxReachedStep}
            onSelectStep={handleSelectStep}
          />
        </div>

        <form onSubmit={handleFormSubmit} className="flex min-h-0 flex-1 flex-col">
          <div ref={bodyRef} className="overlay-scroll min-h-0 flex-1 overflow-y-auto px-6 py-5">
            {/* STEP 1 · PROVIDER & ENDPOINT */}
            {currentStep === 0 && (
              <div className="flex flex-col gap-5">
                <div className="flex flex-col gap-2">
                  <Label className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                    Webhook Provider
                  </Label>
                  <div
                    className="grid gap-3 sm:grid-cols-2"
                    role="group"
                    aria-label="Webhook provider"
                  >
                    <button
                      type="button"
                      aria-pressed={type === "discord"}
                      onClick={() => setType("discord")}
                      className={cn(
                        "flex items-start gap-3 rounded-xl border p-4 text-start transition-all",
                        type === "discord"
                          ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                          : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                      )}
                    >
                      <div
                        className={cn(
                          "mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border",
                          type === "discord"
                            ? "border-primary/40 bg-primary/15 text-primary"
                            : "border-border bg-secondary/70 text-muted-foreground",
                        )}
                      >
                        <MessageSquare className="h-4.5 w-4.5" />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-sm font-semibold">Discord Webhook</span>
                          <span
                            className={cn(
                              "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
                              type === "discord"
                                ? "border-primary bg-primary text-primary-foreground"
                                : "border-border",
                            )}
                          >
                            {type === "discord" && <Check className="h-2.5 w-2.5" />}
                          </span>
                        </div>
                        <p className="text-muted-foreground mt-1 text-xs leading-relaxed">
                          Rich formatted embeds posted straight into a Discord channel.
                        </p>
                      </div>
                    </button>

                    <button
                      type="button"
                      aria-pressed={type === "generic"}
                      onClick={() => setType("generic")}
                      className={cn(
                        "flex items-start gap-3 rounded-xl border p-4 text-start transition-all",
                        type === "generic"
                          ? "border-primary bg-primary/10 text-foreground shadow-2xs"
                          : "border-border bg-surface/50 hover:bg-surface-hover text-foreground",
                      )}
                    >
                      <div
                        className={cn(
                          "mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border",
                          type === "generic"
                            ? "border-primary/40 bg-primary/15 text-primary"
                            : "border-border bg-secondary/70 text-muted-foreground",
                        )}
                      >
                        <ShieldCheck className="h-4.5 w-4.5" />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-sm font-semibold">Generic HMAC-SHA256</span>
                          <span
                            className={cn(
                              "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
                              type === "generic"
                                ? "border-primary bg-primary text-primary-foreground"
                                : "border-border",
                            )}
                          >
                            {type === "generic" && <Check className="h-2.5 w-2.5" />}
                          </span>
                        </div>
                        <p className="text-muted-foreground mt-1 text-xs leading-relaxed">
                          Structured JSON POST with optional{" "}
                          <code className="font-mono text-[0.7rem]">HMAC-SHA256</code> signing.
                        </p>
                      </div>
                    </button>
                  </div>
                </div>

                {/* Name & URL */}
                <div className="flex flex-col gap-4">
                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="wh-dest-name">Destination Name</Label>
                    <Input
                      id="wh-dest-name"
                      value={name}
                      maxLength={80}
                      onChange={(e) => setName(e.target.value)}
                      placeholder={
                        type === "discord"
                          ? "e.g. Team Discord"
                          : "e.g. Automation Receiver"
                      }
                      required
                    />
                  </div>

                  <div className="flex flex-col gap-1.5">
                    <Label htmlFor="wh-dest-url">
                      {editing ? "Replace Webhook URL (Optional)" : "Webhook URL"}
                    </Label>
                    <Input
                      id="wh-dest-url"
                      type="url"
                      dir="ltr"
                      value={url}
                      onChange={(e) => setUrl(e.target.value)}
                      placeholder={editing ? urlEditPlaceholder : urlCreatePlaceholder}
                      required={!editing}
                    />

                    {/* Host Preview Pill */}
                    {parsedUrl ? (
                      <div className="border-border/80 bg-surface/60 mt-0.5 flex flex-wrap items-center gap-2 rounded-lg border px-3 py-1.5 text-xs">
                        <Globe className="text-primary h-3.5 w-3.5 shrink-0" />
                        <span className="text-muted-foreground">Endpoint host:</span>
                        <span className="text-foreground font-mono font-medium">
                          {parsedUrl.host}
                        </span>
                        <Badge
                          variant={parsedUrl.protocol === "https:" ? "secondary" : "warning"}
                          className="px-1.5 py-0 text-[0.65rem] uppercase"
                        >
                          {parsedUrl.protocol.replace(":", "")}
                        </Badge>
                      </div>
                    ) : url.trim().length > 0 ? (
                      <p className="text-destructive text-xs">
                        Enter a valid https:// webhook URL with a hostname.
                      </p>
                    ) : editing?.url_host ? (
                      <div className="border-border/80 bg-surface/60 mt-0.5 flex flex-wrap items-center gap-2 rounded-lg border px-3 py-1.5 text-xs">
                        <Globe className="text-muted-foreground h-3.5 w-3.5 shrink-0" />
                        <span className="text-muted-foreground">Keeping saved host:</span>
                        <span className="text-foreground font-mono font-medium">
                          {editing.url_host}
                        </span>
                      </div>
                    ) : null}

                    {looksLikeDiscordOnGeneric && (
                      <div className="flex items-center justify-between gap-2 pt-0.5 text-xs">
                        <span className="text-info-label">
                          This looks like a Discord webhook URL.
                        </span>
                        <button
                          type="button"
                          onClick={() => setType("discord")}
                          className="text-primary font-medium underline-offset-4 hover:underline"
                        >
                          Switch to Discord
                        </button>
                      </div>
                    )}
                  </div>
                </div>

                {/* Master Enabled + HMAC Signing Switches (Left-Aligned) */}
                <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-4">
                  <div className="flex items-start gap-2.5">
                    <Switch
                      id="wh-dest-enabled"
                      checked={enabled}
                      onCheckedChange={setEnabled}
                      className="mt-0.5 shrink-0"
                    />
                    <div className="flex flex-col gap-0.5">
                      <Label
                        htmlFor="wh-dest-enabled"
                        className="cursor-pointer text-xs font-semibold"
                      >
                        Destination Enabled
                      </Label>
                      <p className="text-muted-foreground text-[0.72rem]">
                        Deliver subscribed events and scheduled digests to this endpoint.
                      </p>
                    </div>
                  </div>

                  {!editing && type === "generic" && (
                    <div className="border-border/60 flex items-start gap-2.5 border-t pt-3">
                      <Switch
                        id="wh-dest-hmac"
                        checked={generateSigningSecret}
                        onCheckedChange={setGenerateSigningSecret}
                        className="mt-0.5 shrink-0"
                      />
                      <div className="flex flex-col gap-0.5">
                        <Label
                          htmlFor="wh-dest-hmac"
                          className="cursor-pointer text-xs font-semibold"
                        >
                          Generate HMAC-SHA256 signing secret
                        </Label>
                        <p className="text-muted-foreground text-[0.72rem]">
                          Creates a one-time secret and signs each request with{" "}
                          <code className="font-mono text-[0.68rem]">
                            X-Silo-Signature: sha256=...
                          </code>{" "}
                          so your receiver can verify authenticity.
                        </p>
                      </div>
                    </div>
                  )}

                  {editing && type === "generic" && (
                    <div className="border-border/60 text-muted-foreground flex items-center gap-2 border-t pt-2.5 text-xs">
                      <KeyRound className="h-3.5 w-3.5 shrink-0" />
                      {editing.has_signing_secret ? (
                        <span>
                          HMAC-SHA256 signing is active. Use <strong>Rotate Secret</strong> on the
                          destination card to generate a replacement secret.
                        </span>
                      ) : (
                        <span>
                          No HMAC-SHA256 signing secret is configured yet. Use{" "}
                          <strong>Rotate Secret</strong> on the destination card to generate one.
                        </span>
                      )}
                    </div>
                  )}
                </div>
              </div>
            )}

            {/* STEP 2 · ALERTS TO ROUTE */}
            {currentStep === 1 && (
              <div className="flex flex-col gap-4">
                {/* Quick Preset Chips */}
                <div className="border-border bg-surface/50 flex flex-col gap-2.5 rounded-xl border p-3.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                      <Bell className="text-primary h-3.5 w-3.5" />
                      Quick Presets
                    </span>
                    <Badge variant="secondary" className="tabular-nums">
                      {selectedEvents.length} / {eventCatalog.length} selected
                    </Badge>
                  </div>

                  <div className="flex flex-wrap gap-1.5">
                    <button
                      type="button"
                      disabled={selectableCatalogIds.length === 0}
                      aria-pressed={allSelectableSelected}
                      onClick={selectAllEvents}
                      className={cn(
                        "inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-45",
                        allSelectableSelected
                          ? "border-primary bg-primary/15 text-foreground"
                          : "border-border bg-background/70 text-muted-foreground hover:bg-accent hover:text-foreground",
                      )}
                    >
                      {allSelectableSelected && <Check className="text-primary h-3 w-3" />}
                      <span>All Alerts</span>
                    </button>

                    {alertPresets.map((preset) => {
                      const eligibleIds = preset.eventIds.filter((id) =>
                        selectableCatalogSet.has(id),
                      );
                      const isActive =
                        eligibleIds.length > 0 &&
                        eligibleIds.every((id) => selectedSet.has(id));
                      return (
                        <button
                          key={preset.id}
                          type="button"
                          disabled={eligibleIds.length === 0}
                          aria-pressed={isActive}
                          onClick={() => togglePreset(preset.eventIds)}
                          className={cn(
                            "inline-flex items-center gap-1.5 rounded-full border px-3 py-1 text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-45",
                            isActive
                              ? "border-primary bg-primary/15 text-foreground"
                              : "border-border bg-background/70 text-muted-foreground hover:bg-accent hover:text-foreground",
                          )}
                        >
                          {isActive && <Check className="text-primary h-3 w-3" />}
                          <span>{preset.label}</span>
                        </button>
                      );
                    })}

                    <button
                      type="button"
                      disabled={selectedEvents.length === 0}
                      onClick={clearAllEvents}
                      className="border-border bg-background/50 text-muted-foreground hover:bg-accent hover:text-foreground inline-flex items-center rounded-full border px-3 py-1 text-xs font-medium transition-all disabled:cursor-not-allowed disabled:opacity-40"
                    >
                      Clear
                    </button>
                  </div>
                </div>

                {!allowInsights && (
                  <div className="border-border/80 bg-surface/60 text-muted-foreground flex items-start gap-2 rounded-lg border px-3 py-2 text-xs">
                    <Lock className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span>
                      Bin Insights is disabled for <strong>{binName}</strong>. Events marked{" "}
                      <strong>Insights required</strong> and the Weekly Bin Digest stay locked
                      until the server owner enables Insights on this Bin.
                    </span>
                  </div>
                )}

                {groupedEvents.length === 0 ? (
                  <div className="border-border bg-surface/40 text-muted-foreground rounded-xl border p-4 text-xs">
                    No webhook event definitions returned by the server.
                  </div>
                ) : (
                  <div className="flex flex-col gap-3">
                    {groupedEvents.map((bucket) => {
                      const Icon = groupIcon(bucket.key);
                      const groupSelectedCount = bucket.events.filter((e) =>
                        selectedSet.has(e.id),
                      ).length;
                      const groupSelectableCount = bucket.events.filter(
                        (e) => !e.requires_insights || allowInsights,
                      ).length;

                      return (
                        <div
                          key={bucket.key}
                          className="border-border bg-surface/40 flex flex-col gap-2.5 rounded-xl border p-3.5"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex items-center gap-2">
                              <Icon className="text-muted-foreground h-3.5 w-3.5 shrink-0" />
                              <span className="text-xs font-semibold tracking-wide uppercase">
                                {bucket.label}
                              </span>
                              <Badge
                                variant="outline"
                                className="px-1.5 py-0 text-[0.65rem] tabular-nums"
                              >
                                {groupSelectedCount}/{bucket.events.length}
                              </Badge>
                            </div>
                            <div className="flex items-center gap-2 text-[0.72rem]">
                              <button
                                type="button"
                                disabled={groupSelectableCount === 0}
                                onClick={() => selectAllInGroup(bucket)}
                                className="text-primary font-medium underline-offset-4 hover:underline disabled:pointer-events-none disabled:opacity-40"
                              >
                                Select All
                              </button>
                              <span className="text-muted-foreground">·</span>
                              <button
                                type="button"
                                disabled={groupSelectedCount === 0}
                                onClick={() => clearGroup(bucket)}
                                className="text-muted-foreground hover:text-foreground font-medium underline-offset-4 hover:underline disabled:pointer-events-none disabled:opacity-40"
                              >
                                Clear
                              </button>
                            </div>
                          </div>

                          <div className="flex flex-col gap-1.5">
                            {bucket.events.map((evt) => {
                              const checked = selectedSet.has(evt.id);
                              const locked = Boolean(evt.requires_insights && !allowInsights);
                              const checkboxId = `wh-evt-${evt.id}`;
                              return (
                                <label
                                  key={evt.id}
                                  htmlFor={checkboxId}
                                  title={
                                    locked
                                      ? "Requires Bin Insights to be enabled for this Bin by the server owner."
                                      : undefined
                                  }
                                  className={cn(
                                    "flex items-start gap-2.5 rounded-lg px-2 py-1.5 transition-colors",
                                    locked
                                      ? "cursor-not-allowed opacity-60"
                                      : "hover:bg-surface/80 cursor-pointer",
                                  )}
                                >
                                  <Checkbox
                                    id={checkboxId}
                                    checked={checked}
                                    disabled={locked}
                                    onCheckedChange={(next) =>
                                      toggleEvent(evt, next === true)
                                    }
                                    className="mt-0.5 shrink-0"
                                  />
                                  <div className="min-w-0 flex-1">
                                    <div className="flex flex-wrap items-center gap-1.5">
                                      <span className="text-foreground text-xs font-medium">
                                        {evt.label}
                                      </span>
                                      {locked && (
                                        <Badge
                                          variant="outline"
                                          className="px-1.5 py-0 text-[0.625rem]"
                                        >
                                          <Lock className="h-2.5 w-2.5" />
                                          Insights required
                                        </Badge>
                                      )}
                                    </div>
                                    <p className="text-muted-foreground mt-0.5 text-[0.72rem] leading-snug">
                                      {evt.description}
                                    </p>
                                  </div>
                                </label>
                              );
                            })}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            )}

            {/* STEP 3 · WEEKLY DIGEST & SAVE */}
            {currentStep === 2 && (
              <div className="flex flex-col gap-5">
                {/* Weekly Bin Digest Schedule */}
                <div className="border-border bg-surface/40 flex flex-col gap-4 rounded-xl border p-4">
                  <div
                    className={cn("flex items-start gap-2.5", !allowInsights && "opacity-60")}
                    title={
                      !allowInsights
                        ? "Requires Bin Insights to be enabled for this Bin by the server owner."
                        : undefined
                    }
                  >
                    <Switch
                      id="wh-dest-digest"
                      checked={allowInsights ? weeklyDigestEnabled : false}
                      disabled={!allowInsights}
                      onCheckedChange={setWeeklyDigestEnabled}
                      className="mt-0.5 shrink-0"
                    />
                    <div className="flex flex-col gap-0.5">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Label
                          htmlFor="wh-dest-digest"
                          className={cn(
                            "flex items-center gap-1.5 text-xs font-semibold",
                            allowInsights ? "cursor-pointer" : "cursor-not-allowed",
                          )}
                        >
                          <Sparkles className="text-primary h-3.5 w-3.5" />
                          Send Weekly Bin Digest
                        </Label>
                        {!allowInsights && (
                          <Badge variant="outline" className="px-1.5 py-0 text-[0.625rem]">
                            <Lock className="h-2.5 w-2.5" />
                            Insights required
                          </Badge>
                        )}
                      </div>
                      <p className="text-muted-foreground text-[0.72rem] leading-snug">
                        Post a scheduled weekly summary of watch time, Direct Play efficiency, top
                        viewer, top binge, top titles, transcode tips, and sharing alerts.
                      </p>
                    </div>
                  </div>

                  <div className="grid gap-3 sm:grid-cols-3">
                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="wh-dest-digest-day" className="text-xs">
                        Day of Week
                      </Label>
                      <Select
                        value={String(weeklyDigestDay)}
                        disabled={!allowInsights || !weeklyDigestEnabled}
                        onValueChange={(v) => setWeeklyDigestDay(Number(v))}
                      >
                        <SelectTrigger id="wh-dest-digest-day" className="w-full">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {WEBHOOK_DAY_OPTIONS.map((d) => (
                            <SelectItem key={d.value} value={String(d.value)}>
                              {d.label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </div>

                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="wh-dest-digest-hour" className="text-xs">
                        Hour
                      </Label>
                      <Select
                        value={String(weeklyDigestHour)}
                        disabled={!allowInsights || !weeklyDigestEnabled}
                        onValueChange={(v) => setWeeklyDigestHour(Number(v))}
                      >
                        <SelectTrigger id="wh-dest-digest-hour" className="w-full">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {WEBHOOK_HOUR_OPTIONS.map((h) => (
                            <SelectItem key={h.value} value={String(h.value)}>
                              {h.label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </div>

                    <div className="flex flex-col gap-1.5">
                      <Label htmlFor="wh-dest-digest-tz" className="text-xs">
                        Timezone
                      </Label>
                      <Input
                        id="wh-dest-digest-tz"
                        value={weeklyDigestTimezone}
                        disabled={!allowInsights || !weeklyDigestEnabled}
                        onChange={(e) => setWeeklyDigestTimezone(e.target.value)}
                        placeholder="America/New_York or UTC"
                      />
                    </div>
                  </div>
                </div>

                {/* Crisp Destination Summary Card */}
                <div className="border-border bg-card/70 flex flex-col gap-3 rounded-xl border p-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-muted-foreground text-xs font-semibold tracking-wide uppercase">
                      Destination Summary
                    </span>
                    <Badge variant={enabled ? "info" : "outline"} className="text-[0.68rem]">
                      {enabled ? "Enabled" : "Paused"}
                    </Badge>
                  </div>

                  <dl className="grid gap-3 text-xs sm:grid-cols-2">
                    <div className="flex flex-col gap-0.5">
                      <dt className="text-muted-foreground">Provider</dt>
                      <dd className="text-foreground flex flex-wrap items-center gap-1.5 font-semibold">
                        <span>
                          {type === "discord" ? "Discord Webhook" : "Generic HMAC-SHA256"}
                        </span>
                        {type === "generic" &&
                          ((!isEdit && generateSigningSecret) ||
                            (isEdit && editing?.has_signing_secret)) && (
                            <Badge variant="secondary" className="px-1.5 py-0 text-[0.625rem]">
                              Signed
                            </Badge>
                          )}
                      </dd>
                    </div>

                    <div className="flex flex-col gap-0.5">
                      <dt className="text-muted-foreground">Destination Name</dt>
                      <dd className="text-foreground truncate font-semibold">
                        {name.trim() || "Untitled Destination"}
                      </dd>
                    </div>

                    <div className="flex flex-col gap-0.5">
                      <dt className="text-muted-foreground">Endpoint Host</dt>
                      <dd className="text-foreground truncate font-mono font-medium">
                        {previewHost || "Not set"}
                      </dd>
                    </div>

                    <div className="flex flex-col gap-0.5">
                      <dt className="text-muted-foreground">Weekly Bin Digest</dt>
                      <dd className="text-foreground font-semibold">
                        {!allowInsights
                          ? "Locked (requires Bin Insights)"
                          : weeklyDigestEnabled
                            ? `${digestDayLabel}s at ${digestHourLabel} (${weeklyDigestTimezone.trim() || "UTC"})`
                            : "Off"}
                      </dd>
                    </div>
                  </dl>

                  <div className="border-border/70 flex flex-col gap-1.5 border-t pt-3">
                    <span className="text-muted-foreground text-[0.7rem] font-medium tabular-nums">
                      Active Real-Time Alerts ({selectedEvents.length})
                    </span>
                    {selectedEvents.length === 0 ? (
                      <span className="text-muted-foreground text-xs">
                        No real-time alerts selected.
                      </span>
                    ) : (
                      <div className="flex flex-wrap gap-1.5">
                        {selectedEvents.slice(0, 6).map((evtId) => (
                          <Badge key={evtId} variant="secondary" className="text-[0.68rem]">
                            {eventLabelMap.get(evtId) ?? evtId}
                          </Badge>
                        ))}
                        {selectedEvents.length > 6 && (
                          <Badge variant="outline" className="text-[0.68rem] tabular-nums">
                            +{selectedEvents.length - 6} more
                          </Badge>
                        )}
                      </div>
                    )}
                  </div>
                </div>

                {selectedEvents.length === 0 && !(allowInsights && weeklyDigestEnabled) && (
                  <p className="text-warning-label text-xs">
                    Tip: No real-time events or weekly digest are selected yet — you can save now
                    and enable events anytime.
                  </p>
                )}
              </div>
            )}
          </div>

          <WizardFooter
            currentStep={currentStep}
            totalSteps={WEBHOOK_WIZARD_STEPS.length}
            busy={saving}
            canAdvance={canAdvanceCurrent}
            submitLabel={isEdit ? "Save Changes" : "Create Destination"}
            savingLabel={isEdit ? "Saving..." : "Creating..."}
            onCancel={() => onOpenChange(false)}
            onBack={handleBack}
            onNext={handleNext}
            extraAction={
              isEdit && currentStep < WEBHOOK_WIZARD_STEPS.length - 1 ? (
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={saving || !step1Valid}
                  onClick={() => void submitForm()}
                >
                  {saving ? (
                    <>
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      Saving...
                    </>
                  ) : (
                    "Save Changes"
                  )}
                </Button>
              ) : undefined
            }
          />
        </form>
      </DialogContent>
    </Dialog>
  );
}
