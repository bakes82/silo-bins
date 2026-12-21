import {
  ArrowLeft,
  Boxes,
  Clapperboard,
  FileClock,
  Home,
  Inbox,
  KeyRound,
  Shield,
  ShieldCheck,
  SlidersHorizontal,
  Users,
  UsersRound,
} from "lucide-react";

import { SideNavItem, SideNavSection } from "@/components/SideNav";
import { Badge } from "@/components/ui/badge";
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
import {
  managerNavGroup,
  type FamilySubSection,
  type NavView,
  type SettingsSubSection,
} from "@/navigation";
import type { BootstrapResponse, BinOverview } from "@/types";

interface BinsSidebarProps {
  bootstrap: BootstrapResponse;
  view: NavView;
  selectedBinId: string;
  binOverview: BinOverview | null;
  rememberedFamilySection?: FamilySubSection;
  rememberedSettingsSection?: SettingsSubSection;
  onSelectView: (next: NavView) => void;
  onSelectBin: (binId: string) => void;
  onNavigate?: () => void;
  embedded?: boolean;
}

export function BinsSidebar({
  bootstrap,
  view,
  selectedBinId,
  binOverview,
  rememberedFamilySection = "members",
  rememberedSettingsSection = "collections",
  onSelectView,
  onSelectBin,
  onNavigate,
  embedded = false,
}: BinsSidebarProps) {
  const { terms } = useTerms();
  const { hasCap } = useServerCapabilities();
  const { viewer } = bootstrap;
  const managedBins = bootstrap.managed_bins ?? [];
  const memberBin = bootstrap.member_bin ?? null;

  const activeBinId =
    view.surface === "manager" ? view.binId : selectedBinId || managedBins[0]?.id || "";
  const activeOverview =
    binOverview && binOverview.bin.id === activeBinId ? binOverview : null;
  const activeBinSummary = managedBins.find((p) => p.id === activeBinId) ?? managedBins[0] ?? null;

  const canSessionsSummary = hasCap("monitor_read") || hasCap("sessions_summary");
  const liveStreamsCount = canSessionsSummary ? activeOverview?.active_streams ?? 0 : 0;
  const membersCount =
    activeOverview?.members?.length ??
    activeBinSummary?.member_count ??
    0;
  const pendingRequestsCount = activeOverview?.pending_requests_count ?? 0;
  const isHelper = activeOverview?.viewer_role === "helper";

  // Determine available sub-sections under Settings & Members based on granted scopes.
  const canCollections = hasCap("collections");
  const canHomeSections = hasCap("home_sections");
  const showInsightsTab =
    viewer.admin ||
    activeOverview?.bin.allow_insights !== false ||
    activeBinSummary?.allow_insights !== false;
  const showWebhooksTab = true;
  const availableSettingsSections: SettingsSubSection[] = [];
  if (canCollections) availableSettingsSections.push("collections");
  if (canHomeSections) availableSettingsSections.push("home");
  if (showInsightsTab) availableSettingsSections.push("insights");
  if (showWebhooksTab) availableSettingsSections.push("webhooks");
  const showSettingsNav = availableSettingsSections.length > 0;
  const targetSettingsSection: SettingsSubSection = availableSettingsSections.includes(
    rememberedSettingsSection,
  )
    ? rememberedSettingsSection
    : availableSettingsSections[0] ?? "webhooks";

  const availableFamilySections: FamilySubSection[] = [];
  if (hasCap("users")) availableFamilySections.push("members");
  if (hasCap("sessions_control") || hasCap("monitor_read")) {
    availableFamilySections.push("time-controls");
  }
  if (hasCap("users") || hasCap("profiles") || hasCap("catalog_read")) {
    availableFamilySections.push("passes");
  }
  if (hasCap("invitations")) availableFamilySections.push("invites");
  const targetFamilySection: FamilySubSection = availableFamilySections.includes(
    rememberedFamilySection,
  )
    ? rememberedFamilySection
    : availableFamilySections[0] ?? "members";

  // HH-12: Skip the household switcher when only one household is authorized for a non-admin.
  const showBinSwitcher = managedBins.length > 1 || (viewer.admin && managedBins.length > 0);
  const activeGroup = view.surface === "manager" ? managerNavGroup(view.section) : null;

  const go = (next: NavView) => {
    onSelectView(next);
    onNavigate?.();
  };

  return (
    <aside
      data-layout={embedded ? "drawer" : "desktop"}
      className={cn(
        "border-sidebar-border/70 bg-sidebar/92 flex w-[240px] flex-col border-e backdrop-blur-2xl",
        embedded
          ? "relative h-full w-full border-e-0 [&_nav_a]:min-h-11 [&_nav_button]:min-h-11"
          : "fixed start-0 top-0 bottom-0 z-40",
      )}
    >
      {/* Brand header */}
      <div className="px-4 pt-5 pb-3">
        <div className="flex items-center gap-2.5 px-1">
          <div className="border-border/80 bg-surface text-primary flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border shadow-sm">
            <Boxes className="h-[18px] w-[18px]" />
          </div>
          <div className="min-w-0">
            <div className="truncate text-[0.9375rem] leading-tight font-extrabold tracking-tight">
              Silo {terms.group_plural}
            </div>
            <div className="text-muted-foreground truncate text-[0.6875rem]">
              Delegated {terms.group_plural}
            </div>
          </div>
        </div>

        {/* Back to Silo */}
        <a
          href={viewer.admin ? "/admin/plugins" : "/"}
          onClick={onNavigate}
          className="text-muted-foreground hover:text-foreground hover:bg-accent/70 mt-3 flex items-center gap-2 rounded-xl px-2.5 py-2 text-[0.8125rem] font-medium transition-colors duration-150"
        >
          <ArrowLeft className="h-4 w-4 shrink-0" />
          <span className="truncate">
            {viewer.admin ? "Back to Silo Admin" : "Back to Silo"}
          </span>
        </a>
      </div>

      <div className="border-sidebar-section-divider/70 mx-4 mb-3 border-t" />

      {/* Nav sections */}
      <nav
        aria-label="Silo Bins navigation"
        className="sidebar-scroll flex-1 space-y-5 overflow-y-auto px-3 pb-4"
      >
        {viewer.admin && (
          <SideNavSection id="owner" label="Owner Setup" idPrefix="bins-nav">
            <SideNavItem
              label={terms.group_plural}
              icon={Boxes}
              active={view.surface === "owner" && view.section === "bins"}
              badge={
                managedBins.length > 0 ? (
                  <span className="bg-secondary text-secondary-foreground rounded-full px-1.5 py-px text-[0.625rem] font-semibold tabular-nums">
                    {managedBins.length}
                  </span>
                ) : undefined
              }
              onClick={() => go({ surface: "owner", section: "bins" })}
            />
            <SideNavItem
              label="Delegated Audit"
              icon={FileClock}
              active={view.surface === "owner" && view.section === "audit"}
              onClick={() => go({ surface: "owner", section: "audit" })}
            />
          </SideNavSection>
        )}

        {managedBins.length > 0 && (
          <>
            {showBinSwitcher ? (
              <div className="mb-3 px-1">
                <div className="text-muted-foreground/80 mb-1.5 px-2 text-[0.65rem] font-semibold tracking-wider uppercase">
                  Active {terms.group_singular}
                </div>
                <Select
                  value={activeBinId}
                  onValueChange={(nextBinId) => {
                    onSelectBin(nextBinId);
                    if (view.surface === "manager") {
                      onSelectView({
                        surface: "manager",
                        binId: nextBinId,
                        section: view.section,
                      });
                    } else {
                      onSelectView({
                        surface: "manager",
                        binId: nextBinId,
                        section: "overview",
                      });
                    }
                    onNavigate?.();
                  }}
                >
                  <SelectTrigger
                    size="sm"
                    aria-label={`Select ${terms.group_singular}`}
                    className="border-sidebar-border bg-sidebar-accent/70 h-8.5 w-full rounded-lg text-xs font-medium"
                  >
                    <SelectValue placeholder={`Choose a ${terms.group_singular}`} />
                  </SelectTrigger>
                  <SelectContent>
                    {managedBins.map((bin) => (
                      <SelectItem key={bin.id} value={bin.id}>
                        {bin.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            ) : activeBinSummary ? (
              <div className="border-sidebar-border/60 bg-sidebar-accent/35 mb-3 rounded-xl border px-3 py-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-muted-foreground text-[0.625rem] font-semibold tracking-wider uppercase">
                    {terms.group_singular}
                  </span>
                  {isHelper && (
                    <Badge variant="info" className="gap-1 px-1.5 py-0 text-[0.625rem]">
                      <ShieldCheck className="h-2.5 w-2.5" />
                      {terms.helper_role}
                    </Badge>
                  )}
                </div>
                <div
                  className="text-sidebar-foreground mt-0.5 truncate text-xs font-semibold"
                  title={activeBinSummary.name}
                >
                  {activeBinSummary.name}
                </div>
              </div>
            ) : null}

            {/* HH-12: 4 Everyday Bin Destinations */}
            <SideNavSection id="household" label="Manage" idPrefix="bins-nav">
              <SideNavItem
                label="Home"
                icon={Home}
                active={activeGroup === "home"}
                badge={
                  liveStreamsCount > 0 ? (
                    <span className="live-badge">{liveStreamsCount} live</span>
                  ) : undefined
                }
                onClick={() =>
                  go({ surface: "manager", binId: activeBinId, section: "overview" })
                }
              />
              <SideNavItem
                label="Requests"
                icon={Inbox}
                active={activeGroup === "requests"}
                badge={
                  pendingRequestsCount > 0 ? (
                    <span className="bg-primary text-primary-foreground rounded-full px-1.5 py-px text-[0.625rem] font-semibold tabular-nums">
                      {pendingRequestsCount}
                    </span>
                  ) : undefined
                }
                onClick={() =>
                  go({ surface: "manager", binId: activeBinId, section: "requests" })
                }
              />
              <SideNavItem
                label="Members"
                icon={UsersRound}
                active={activeGroup === "family"}
                badge={
                  membersCount > 0 ? (
                    <span className="bg-secondary text-secondary-foreground rounded-full px-1.5 py-px text-[0.625rem] font-semibold tabular-nums">
                      {membersCount}
                    </span>
                  ) : undefined
                }
                onClick={() =>
                  go({
                    surface: "manager",
                    binId: activeBinId,
                    section: targetFamilySection,
                  })
                }
              />
              {showSettingsNav && (
                <SideNavItem
                  label="Settings"
                  icon={SlidersHorizontal}
                  active={activeGroup === "settings"}
                  onClick={() =>
                    go({
                      surface: "manager",
                      binId: activeBinId,
                      section: targetSettingsSection,
                    })
                  }
                />
              )}
            </SideNavSection>
          </>
        )}

        {memberBin && (
          <SideNavSection id="my-bin" label={`My ${terms.group_singular}`} idPrefix="bins-nav">
            <SideNavItem
              label={memberBin.name}
              icon={Home}
              active={view.surface === "member"}
              onClick={() => go({ surface: "member" })}
            />
          </SideNavSection>
        )}

        {viewer.admin && (
          <SideNavSection id="silo-core" label="Silo Core" idPrefix="bins-nav">
            <SideNavItem
              label="Access Groups"
              icon={Shield}
              href="/admin/access-groups"
              onClick={onNavigate}
            />
            <SideNavItem
              label="Users"
              icon={Users}
              href="/admin/users"
              onClick={onNavigate}
            />
            <SideNavItem
              label="Plugin Permissions"
              icon={KeyRound}
              href="/admin/plugins"
              onClick={onNavigate}
            />
            <SideNavItem
              label="Silo Home"
              icon={Clapperboard}
              href="/"
              onClick={onNavigate}
            />
          </SideNavSection>
        )}
      </nav>

      {/* Viewer footer card */}
      <div className="border-sidebar-border/60 shrink-0 border-t px-3 pt-3 pb-4">
        <div className="border-sidebar-border/70 bg-sidebar-accent/40 rounded-xl border px-3 py-2.5">
          <div className="flex items-center justify-between gap-2">
            <span className="text-muted-foreground text-[0.625rem] font-semibold tracking-[0.18em] uppercase">
              Signed In
            </span>
            {viewer.admin ? (
              <Badge variant="default" className="px-1.5 py-0 text-[0.625rem]">
                Admin
              </Badge>
            ) : isHelper ? (
              <Badge variant="info" className="px-1.5 py-0 text-[0.625rem]">
                {terms.helper_role}
              </Badge>
            ) : null}
          </div>
          <div className="text-sidebar-foreground mt-1 truncate text-xs font-semibold">
            {viewer.username || "User"}
          </div>
          <div className="text-muted-foreground mt-0.5 flex items-center justify-between gap-2 text-[0.6875rem]">
            <span className="truncate">
              {viewer.profile_name ? `Profile: ${viewer.profile_name}` : "No active profile"}
            </span>
            {!viewer.admin && !viewer.profile_primary && (
              <span className="text-warning-label shrink-0 font-medium">Read-only</span>
            )}
          </div>
        </div>
      </div>
    </aside>
  );
}
