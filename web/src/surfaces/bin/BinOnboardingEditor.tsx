import {
  ArrowDown,
  ArrowUp,
  BookOpen,
  ExternalLink,
  Layers,
  ListChecks,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Smartphone,
  Sparkles,
  Trash2,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { api, getErrorMessage } from "@/api";
import { ErrorBanner, LoadingView } from "@/components/StateScreens";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Textarea } from "@/components/ui/textarea";
import { formatDateTime, formatRelativeTime, safeHttpUrl } from "@/lib/format";
import { useTerms } from "@/lib/terminology";
import { cn } from "@/lib/utils";
import type { AccessGroup, OnboardingLink, BinOnboardingConfig } from "@/types";

interface BinOnboardingEditorProps {
  binId: string;
  binName: string;
  subGroups?: AccessGroup[];
  readOnly: boolean;
}

const PLATFORM_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: "web", label: "Web" },
  { value: "apple", label: "Apple TV / iOS" },
  { value: "android", label: "Android / Android TV" },
  { value: "roku", label: "Roku" },
  { value: "desktop", label: "Desktop" },
  { value: "other", label: "Other" },
];

export function BinOnboardingEditor({
  binId,
  binName,
  subGroups = [],
  readOnly,
}: BinOnboardingEditorProps) {
  const { terms } = useTerms();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [resetting, setResetting] = useState(false);

  // "default" or String(subGroup.id)
  const [activeScope, setActiveScope] = useState<string>("default");
  const [binDefaultCfg, setBinDefaultCfg] = useState<BinOnboardingConfig | null>(null);
  const [subBinOverrides, setSubBinOverrides] = useState<Record<string, BinOnboardingConfig>>({});
  const [draftingSubOverride, setDraftingSubOverride] = useState(false);

  const [enabled, setEnabled] = useState(true);
  const [headline, setHeadline] = useState("");
  const [welcomeMessage, setWelcomeMessage] = useState("");
  const [houseRules, setHouseRules] = useState<string[]>([]);
  const [newRule, setNewRule] = useState("");
  const [showDirectPlayTips, setShowDirectPlayTips] = useState(true);
  const [showApplyHomeStep, setShowApplyHomeStep] = useState(true);
  const [appLinks, setAppLinks] = useState<OnboardingLink[]>([]);
  const [newLinkLabel, setNewLinkLabel] = useState("");
  const [newLinkUrl, setNewLinkUrl] = useState("");
  const [newLinkPlatform, setNewLinkPlatform] = useState("apple");
  const [updatedAt, setUpdatedAt] = useState<string | undefined>(undefined);
  const requestIdRef = useRef(0);

  const selectedSubGroup = useMemo(
    () => (activeScope === "default" ? null : subGroups.find((g) => String(g.id) === activeScope) ?? null),
    [activeScope, subGroups],
  );
  const hasStoredSubOverride = Boolean(
    selectedSubGroup && subBinOverrides[String(selectedSubGroup.id)],
  );
  const isInheritingSubBin = Boolean(
    selectedSubGroup && !hasStoredSubOverride && !draftingSubOverride,
  );

  const applyFormFromConfig = useCallback((cfg: BinOnboardingConfig) => {
    setEnabled(Boolean(cfg.enabled));
    setHeadline(cfg.headline ?? "");
    setWelcomeMessage(cfg.welcome_message ?? "");
    setHouseRules(Array.isArray(cfg.house_rules) ? [...cfg.house_rules] : []);
    setShowDirectPlayTips(cfg.show_direct_play_tips !== false);
    setShowApplyHomeStep(cfg.show_apply_home_step !== false);
    setAppLinks(
      Array.isArray(cfg.custom_app_links) ? cfg.custom_app_links.map((l) => ({ ...l })) : [],
    );
    setUpdatedAt(cfg.updated_at ?? undefined);
  }, []);

  const hydrateFromServer = useCallback(
    (data: BinOnboardingConfig, scopeToLoad: string) => {
      const overrides = data.sub_bin_overrides ?? {};
      setBinDefaultCfg(data);
      setSubBinOverrides(overrides);
      setDraftingSubOverride(false);
      if (scopeToLoad !== "default" && overrides[scopeToLoad]) {
        applyFormFromConfig(overrides[scopeToLoad]);
      } else {
        applyFormFromConfig(data);
      }
    },
    [applyFormFromConfig],
  );

  const load = useCallback(async () => {
    const reqId = ++requestIdRef.current;
    setLoading(true);
    setError(null);
    try {
      const cfg = await api.getBinOnboarding(binId);
      if (reqId !== requestIdRef.current) return;
      hydrateFromServer(cfg, activeScope);
    } catch (err) {
      if (reqId !== requestIdRef.current) return;
      setError(getErrorMessage(err, "Failed to load Onboarding Guide settings."));
    } finally {
      if (reqId === requestIdRef.current) {
        setLoading(false);
      }
    }
  }, [binId, activeScope, hydrateFromServer]);

  useEffect(() => {
    setActiveScope("default");
    setDraftingSubOverride(false);
    setNewRule("");
    setNewLinkLabel("");
    setNewLinkUrl("");
  }, [binId]);

  useEffect(() => {
    void load();
    return () => {
      requestIdRef.current += 1;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [binId]);

  function handleSelectScope(nextScope: string) {
    setActiveScope(nextScope);
    setDraftingSubOverride(false);
    setNewRule("");
    setNewLinkLabel("");
    setNewLinkUrl("");
    if (nextScope !== "default" && subBinOverrides[nextScope]) {
      applyFormFromConfig(subBinOverrides[nextScope]);
    } else if (binDefaultCfg) {
      applyFormFromConfig(binDefaultCfg);
    }
  }

  function handleStartSubBinOverride() {
    if (!selectedSubGroup || !binDefaultCfg) return;
    setDraftingSubOverride(true);
    applyFormFromConfig({
      ...binDefaultCfg,
      headline: `Welcome to ${selectedSubGroup.name}`,
      updated_at: undefined,
    });
  }

  async function handleResetSubBinOverride() {
    if (!selectedSubGroup) return;
    setResetting(true);
    try {
      const saved = await api.deleteSubBinOnboarding(binId, selectedSubGroup.id);
      hydrateFromServer(saved, String(selectedSubGroup.id));
      toast.success(`Reset "${selectedSubGroup.name}" to inherit ${terms.group_singular} Default.`);
    } catch (err) {
      toast.error(
        getErrorMessage(err, `Failed to reset ${terms.subgroup_singular} onboarding guide.`),
      );
    } finally {
      setResetting(false);
    }
  }

  function handleAddRule() {
    const clean = newRule.trim();
    if (!clean) return;
    setHouseRules((prev) => [...prev, clean]);
    setNewRule("");
  }

  function moveRule(index: number, delta: -1 | 1) {
    const target = index + delta;
    if (target < 0 || target >= houseRules.length) return;
    setHouseRules((prev) => {
      const next = [...prev];
      const [item] = next.splice(index, 1);
      next.splice(target, 0, item);
      return next;
    });
  }

  function updateRuleText(index: number, value: string) {
    setHouseRules((prev) => prev.map((r, i) => (i === index ? value : r)));
  }

  function removeRule(index: number) {
    setHouseRules((prev) => prev.filter((_, i) => i !== index));
  }

  function handleAddLink() {
    const label = newLinkLabel.trim();
    const rawUrl = newLinkUrl.trim();
    if (!label || !rawUrl) {
      toast.error("Enter both a label and URL for the app link.");
      return;
    }
    const validUrl = safeHttpUrl(rawUrl);
    if (!validUrl) {
      toast.error("App link URL must start with http:// or https://.");
      return;
    }
    setAppLinks((prev) => [...prev, { label, url: validUrl, platform: newLinkPlatform }]);
    setNewLinkLabel("");
    setNewLinkUrl("");
  }

  function removeLink(index: number) {
    setAppLinks((prev) => prev.filter((_, i) => i !== index));
  }

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    const pendingRule = newRule.trim();
    const cleanRules = [
      ...houseRules.map((r) => r.trim()).filter(Boolean),
      ...(pendingRule ? [pendingRule] : []),
    ];

    const rawLinks: OnboardingLink[] = appLinks
      .map((l) => ({
        label: l.label.trim(),
        url: l.url.trim(),
        platform: l.platform?.trim() || "other",
      }))
      .filter((l) => l.label && l.url);

    const pendingLinkLabel = newLinkLabel.trim();
    const pendingLinkUrl = newLinkUrl.trim();
    const hasCompletePendingLink = Boolean(pendingLinkLabel && pendingLinkUrl);
    if (hasCompletePendingLink) {
      rawLinks.push({
        label: pendingLinkLabel,
        url: pendingLinkUrl,
        platform: newLinkPlatform?.trim() || "other",
      });
    }

    const cleanLinks: OnboardingLink[] = [];
    for (const link of rawLinks) {
      const validUrl = safeHttpUrl(link.url);
      if (!validUrl) {
        toast.error(`App link "${link.label}" must use a valid http:// or https:// URL.`);
        return;
      }
      cleanLinks.push({ ...link, url: validUrl });
    }

    setSaving(true);
    try {
      const payload: BinOnboardingConfig = {
        enabled,
        headline: headline.trim(),
        welcome_message: welcomeMessage.trim(),
        house_rules: cleanRules,
        show_direct_play_tips: showDirectPlayTips,
        show_apply_home_step: showApplyHomeStep,
        custom_app_links: cleanLinks,
      };
      const saved = selectedSubGroup
        ? await api.updateSubBinOnboarding(binId, selectedSubGroup.id, payload)
        : await api.updateBinOnboarding(binId, payload);
      hydrateFromServer(saved, activeScope);
      if (pendingRule) setNewRule("");
      if (hasCompletePendingLink) {
        setNewLinkLabel("");
        setNewLinkUrl("");
      }
      toast.success(
        selectedSubGroup
          ? `Saved Onboarding Guide for "${selectedSubGroup.name}".`
          : "Saved Bin Default Onboarding Guide.",
      );
    } catch (err) {
      toast.error(getErrorMessage(err, "Failed to save Onboarding Guide."));
    } finally {
      setSaving(false);
    }
  }

  if (loading) {
    return <LoadingView label="Loading Onboarding Guide settings..." />;
  }

  return (
    <div className="space-y-6">
      {error && <ErrorBanner message={error} onRetry={() => void load()} />}

      <Card>
        <CardHeader className="flex flex-col gap-3">
          <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
            <div>
              <CardTitle className="flex flex-wrap items-center gap-2">
                <BookOpen className="text-primary h-4 w-4" />
                New-Member Onboarding Guide &amp; Guidelines
                {isInheritingSubBin ? (
                  <Badge variant="outline">Inheriting {terms.group_singular} Default</Badge>
                ) : (
                  <Badge variant={enabled ? "success" : "secondary"}>
                    {enabled ? `Active in My ${terms.group_singular}` : "Disabled"}
                  </Badge>
                )}
              </CardTitle>
              <CardDescription>
                Customize the interactive welcome checklist and {terms.group_singular} guidelines shown in{" "}
                <strong>My {terms.group_singular}</strong> for <strong>{binName}</strong> — or override per{" "}
                {terms.subgroup_singular}.
              </CardDescription>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {updatedAt && !isInheritingSubBin && (
                <span
                  className="text-muted-foreground text-xs"
                  title={formatDateTime(updatedAt)}
                >
                  Saved {formatRelativeTime(updatedAt)}
                </span>
              )}
              {selectedSubGroup && hasStoredSubOverride && !readOnly && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => void handleResetSubBinOverride()}
                  disabled={resetting || saving}
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  {resetting ? "Resetting..." : "Reset to Bin Default"}
                </Button>
              )}
              <Button size="sm" variant="outline" onClick={() => void load()} disabled={loading}>
                <RefreshCw className="h-3.5 w-3.5" />
                Refresh
              </Button>
            </div>
          </div>

          {subGroups.length > 0 && (
            <div className="border-border bg-surface/50 flex flex-wrap items-center gap-1.5 rounded-xl border p-1.5">
              <button
                type="button"
                onClick={() => handleSelectScope("default")}
                className={cn(
                  "inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors",
                  activeScope === "default"
                    ? "bg-primary text-primary-foreground shadow-xs"
                    : "text-muted-foreground hover:bg-accent hover:text-foreground",
                )}
              >
                <BookOpen className="h-3.5 w-3.5" />
                Bin Default
              </button>
              {subGroups.map((sg) => {
                const key = String(sg.id);
                const hasCustom = Boolean(subBinOverrides[key]);
                const active = activeScope === key;
                return (
                  <button
                    key={sg.id}
                    type="button"
                    onClick={() => handleSelectScope(key)}
                    className={cn(
                      "inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors",
                      active
                        ? "bg-primary text-primary-foreground shadow-xs"
                        : "text-muted-foreground hover:bg-accent hover:text-foreground",
                    )}
                  >
                    <Layers className="h-3.5 w-3.5" />
                    <span>{sg.name}</span>
                    {hasCustom && (
                      <span
                        className={cn(
                          "rounded-full px-1.5 py-0 text-[0.62rem] font-semibold",
                          active
                            ? "bg-primary-foreground/20 text-primary-foreground"
                            : "bg-primary/15 text-primary",
                        )}
                      >
                        Custom
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          )}
        </CardHeader>

        <CardContent>
          {isInheritingSubBin && selectedSubGroup ? (
            <div className="border-border bg-surface/50 flex flex-col items-start justify-between gap-4 rounded-xl border border-dashed p-6 sm:flex-row sm:items-center">
              <div className="space-y-1">
                <div className="flex items-center gap-2 text-sm font-semibold">
                  <Layers className="text-primary h-4 w-4" />
                  {selectedSubGroup.name} currently inherits the {terms.group_singular} Default
                  guide
                </div>
                <p className="text-muted-foreground text-xs leading-relaxed">
                  Members in <strong>{selectedSubGroup.name}</strong> see the {terms.group_singular}{" "}
                  Default welcome message, guidelines, and app links. Create a{" "}
                  {terms.subgroup_singular} override to tailor the welcome checklist or rules
                  specifically for them (or disable onboarding for this {terms.subgroup_singular}).
                </p>
              </div>
              {!readOnly && (
                <Button
                  type="button"
                  size="sm"
                  className="shrink-0"
                  onClick={handleStartSubBinOverride}
                >
                  <Sparkles className="h-3.5 w-3.5" />
                  Customize for {selectedSubGroup.name}
                </Button>
              )}
            </div>
          ) : (
          <form onSubmit={handleSave} className="flex flex-col gap-6">
            {/* Master Enable Toggle — LEFT aligned */}
            <div className="border-border bg-surface/60 flex items-start gap-2.5 rounded-xl border px-4 py-3.5">
              <Switch
                id="onb-enabled"
                checked={enabled}
                disabled={readOnly}
                onCheckedChange={setEnabled}
                className="mt-0.5 shrink-0"
              />
              <div>
                <Label htmlFor="onb-enabled" className="cursor-pointer text-sm font-semibold">
                  Enable New-Member Onboarding Wizard in My Bin
                </Label>
                <p className="text-muted-foreground text-xs">
                  Displays a friendly step-by-step setup guide at the top of My Bin until each
                  member marks it complete. Members can reopen it anytime.
                </p>
              </div>
            </div>

            {/* Welcome Copy */}
            <div className="grid gap-4">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="onb-headline">Welcome Headline</Label>
                <Input
                  id="onb-headline"
                  value={headline}
                  disabled={readOnly}
                  onChange={(e) => setHeadline(e.target.value)}
                  placeholder={`Welcome to ${binName}!`}
                />
              </div>

              <div className="flex flex-col gap-1.5">
                <Label htmlFor="onb-message">Welcome Message</Label>
                <Textarea
                  id="onb-message"
                  value={welcomeMessage}
                  disabled={readOnly}
                  onChange={(e) => setWelcomeMessage(e.target.value)}
                  placeholder="Share a quick hello, how to request new movies or shows, and who to message if anything needs attention..."
                  rows={3}
                />
              </div>
            </div>

            {/* Built-in Steps Toggles — ALL LEFT aligned */}
            <div className="border-border bg-surface/40 flex flex-col gap-3.5 rounded-xl border p-4">
              <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                <Sparkles className="h-3.5 w-3.5" />
                Included Checklist Steps
              </div>

              <div className="grid gap-3.5 sm:grid-cols-2">
                <div className="flex items-start gap-2.5">
                  <Switch
                    id="onb-direct-tips"
                    checked={showDirectPlayTips}
                    disabled={readOnly}
                    onCheckedChange={setShowDirectPlayTips}
                    className="mt-0.5 shrink-0"
                  />
                  <div>
                    <Label
                      htmlFor="onb-direct-tips"
                      className="cursor-pointer text-xs font-semibold"
                    >
                      Show Direct Play Device Setup Tips
                    </Label>
                    <p className="text-muted-foreground text-[0.7rem]">
                      Includes 3 concise tips on Original quality, native apps, and SRT subtitles.
                    </p>
                  </div>
                </div>

                <div className="flex items-start gap-2.5">
                  <Switch
                    id="onb-home-step"
                    checked={showApplyHomeStep}
                    disabled={readOnly}
                    onCheckedChange={setShowApplyHomeStep}
                    className="mt-0.5 shrink-0"
                  />
                  <div>
                    <Label
                      htmlFor="onb-home-step"
                      className="cursor-pointer text-xs font-semibold"
                    >
                      Show 1-Click Apply Home Screen Step
                    </Label>
                    <p className="text-muted-foreground text-[0.7rem]">
                      Lets new members apply your Bin&apos;s Default Home Screen right inside the
                      checklist.
                    </p>
                  </div>
                </div>
              </div>
            </div>

            {/* Bin Guidelines List */}
            <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-4">
              <div>
                <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                  <ListChecks className="h-3.5 w-3.5" />
                  Bin Guidelines
                </div>
                <p className="text-muted-foreground mt-0.5 text-xs">
                  Add clear expectations (e.g. don&apos;t share passwords, use Original quality,
                  respect shared stream limits).
                </p>
              </div>

              {houseRules.length > 0 && (
                <div className="space-y-2">
                  {houseRules.map((rule, idx) => (
                    <div
                      key={idx}
                      className="border-border bg-background/70 flex items-center gap-2 rounded-lg border px-2.5 py-2"
                    >
                      <span className="bg-secondary text-muted-foreground flex h-6 w-6 shrink-0 items-center justify-center rounded-md text-xs font-semibold tabular-nums">
                        {idx + 1}
                      </span>
                      <Input
                        value={rule}
                        disabled={readOnly}
                        onChange={(e) => updateRuleText(idx, e.target.value)}
                        className="h-8 flex-1 text-xs"
                        aria-label={`Guideline ${idx + 1}`}
                      />
                      {!readOnly && (
                        <div className="flex shrink-0 items-center gap-1">
                          <Button
                            type="button"
                            size="icon-sm"
                            variant="outline"
                            aria-label="Move rule up"
                            disabled={idx === 0}
                            onClick={() => moveRule(idx, -1)}
                          >
                            <ArrowUp className="h-3.5 w-3.5" />
                          </Button>
                          <Button
                            type="button"
                            size="icon-sm"
                            variant="outline"
                            aria-label="Move rule down"
                            disabled={idx === houseRules.length - 1}
                            onClick={() => moveRule(idx, 1)}
                          >
                            <ArrowDown className="h-3.5 w-3.5" />
                          </Button>
                          <Button
                            type="button"
                            size="icon-sm"
                            variant="outline"
                            aria-label="Remove rule"
                            className="text-destructive hover:text-destructive"
                            onClick={() => removeRule(idx)}
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </Button>
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              )}

              {!readOnly && (
                <div className="flex flex-col gap-2 sm:flex-row">
                  <Input
                    value={newRule}
                    onChange={(e) => setNewRule(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") {
                        e.preventDefault();
                        handleAddRule();
                      }
                    }}
                    placeholder="Add a guideline (e.g. Keep playback on Original quality for smooth streaming)"
                    className="flex-1"
                  />
                  <Button
                    type="button"
                    variant="secondary"
                    disabled={!newRule.trim()}
                    onClick={handleAddRule}
                  >
                    <Plus className="h-4 w-4" />
                    Add Rule
                  </Button>
                </div>
              )}
            </div>

            {/* Optional Custom App Download Links */}
            <div className="border-border bg-surface/40 flex flex-col gap-3 rounded-xl border p-4">
              <div>
                <div className="text-muted-foreground flex items-center gap-1.5 text-xs font-semibold tracking-wide uppercase">
                  <Smartphone className="h-3.5 w-3.5" />
                  Custom App Download Links (Optional)
                </div>
                <p className="text-muted-foreground mt-0.5 text-xs">
                  Provide direct download or setup URLs for your members&apos; preferred devices.
                  If empty, My Bin shows clean default setup tips for Web, Apple TV / iOS, Android,
                  and Roku.
                </p>
              </div>

              {appLinks.length > 0 && (
                <div className="space-y-2">
                  {appLinks.map((link, idx) => {
                    const safeHref = safeHttpUrl(link.url);
                    return (
                      <div
                        key={`${link.label}-${idx}`}
                        className="border-border bg-background/70 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2"
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="text-xs font-semibold">{link.label}</span>
                            {link.platform && (
                              <Badge variant="outline" className="px-1.5 py-0 text-[0.65rem] capitalize">
                                {link.platform}
                              </Badge>
                            )}
                          </div>
                          {safeHref ? (
                            <a
                              href={safeHref}
                              target="_blank"
                              rel="noopener noreferrer"
                              className="text-muted-foreground hover:text-primary mt-0.5 inline-flex max-w-full items-center gap-1 truncate font-mono text-[0.7rem] hover:underline"
                            >
                              <ExternalLink className="h-2.5 w-2.5 shrink-0" />
                              <span className="truncate">{safeHref}</span>
                            </a>
                          ) : (
                            <span className="text-destructive-label mt-0.5 block truncate font-mono text-[0.7rem]">
                              Invalid URL (must use http:// or https://): {link.url}
                            </span>
                          )}
                        </div>
                        {!readOnly && (
                          <Button
                            type="button"
                            size="icon-sm"
                            variant="outline"
                            aria-label={`Remove ${link.label}`}
                            className="text-destructive hover:text-destructive shrink-0"
                            onClick={() => removeLink(idx)}
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </Button>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {!readOnly && (
                <div className="grid gap-2.5 sm:grid-cols-12 sm:items-end">
                  <div className="flex flex-col gap-1.5 sm:col-span-3">
                    <Label htmlFor="onb-link-platform" className="text-xs">
                      Platform
                    </Label>
                    <Select value={newLinkPlatform} onValueChange={setNewLinkPlatform}>
                      <SelectTrigger id="onb-link-platform">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {PLATFORM_OPTIONS.map((opt) => (
                          <SelectItem key={opt.value} value={opt.value}>
                            {opt.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>

                  <div className="flex flex-col gap-1.5 sm:col-span-3">
                    <Label htmlFor="onb-link-label" className="text-xs">
                      Label
                    </Label>
                    <Input
                      id="onb-link-label"
                      value={newLinkLabel}
                      onChange={(e) => setNewLinkLabel(e.target.value)}
                      placeholder="Silo for Apple TV"
                    />
                  </div>

                  <div className="flex flex-col gap-1.5 sm:col-span-4">
                    <Label htmlFor="onb-link-url" className="text-xs">
                      URL
                    </Label>
                    <Input
                      id="onb-link-url"
                      type="url"
                      value={newLinkUrl}
                      onChange={(e) => setNewLinkUrl(e.target.value)}
                      placeholder="https://apps.apple.com/..."
                    />
                  </div>

                  <div className="sm:col-span-2">
                    <Button
                      type="button"
                      variant="secondary"
                      className="w-full"
                      disabled={!newLinkLabel.trim() || !newLinkUrl.trim()}
                      onClick={handleAddLink}
                    >
                      <Plus className="h-4 w-4" />
                      Add
                    </Button>
                  </div>
                </div>
              )}
            </div>

            {!readOnly && (
              <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
                {selectedSubGroup && draftingSubOverride && !hasStoredSubOverride && (
                  <Button
                    type="button"
                    variant="outline"
                    disabled={saving}
                    onClick={() => handleSelectScope(String(selectedSubGroup.id))}
                  >
                    Cancel Override
                  </Button>
                )}
                <Button type="submit" disabled={saving}>
                  <Save className="h-4 w-4" />
                  {saving
                    ? "Saving..."
                    : selectedSubGroup
                      ? `Save Guide for ${selectedSubGroup.name}`
                      : "Save Bin Default Guide"}
                </Button>
              </div>
            )}
          </form>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
