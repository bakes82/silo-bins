import { Boxes, Menu, X } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";

import { NotificationBell } from "@/components/NotificationBell";
import { PageFrame } from "@/components/page/PageHeader";
import { BinsSidebar } from "@/components/BinsSidebar";
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { useTerms } from "@/lib/terminology";
import {
  navViewTitle,
  type FamilySubSection,
  type NavView,
  type SettingsSubSection,
} from "@/navigation";
import type { BootstrapResponse, BinOverview } from "@/types";

const DESKTOP_MEDIA_QUERY = "(min-width: 64rem)";

interface BinsShellProps {
  bootstrap: BootstrapResponse;
  view: NavView;
  selectedBinId: string;
  binOverview: BinOverview | null;
  rememberedFamilySection?: FamilySubSection;
  rememberedSettingsSection?: SettingsSubSection;
  onSelectView: (next: NavView) => void;
  onSelectBin: (binId: string) => void;
  children: ReactNode;
}

export function BinsShell({
  bootstrap,
  view,
  selectedBinId,
  binOverview,
  rememberedFamilySection = "members",
  rememberedSettingsSection = "collections",
  onSelectView,
  onSelectBin,
  children,
}: BinsShellProps) {
  const { terms } = useTerms();
  const [mobileOpen, setMobileOpen] = useState(false);

  useEffect(() => {
    const media = window.matchMedia(DESKTOP_MEDIA_QUERY);
    const onChange = (event: MediaQueryListEvent) => {
      if (event.matches) setMobileOpen(false);
    };
    media.addEventListener("change", onChange);
    return () => media.removeEventListener("change", onChange);
  }, []);

  const currentBinName =
    view.surface === "manager"
      ? (bootstrap.managed_bins ?? []).find((p) => p.id === view.binId)?.name
      : view.surface === "member"
        ? bootstrap.member_bin?.name
        : undefined;

  const mobileTitle = navViewTitle(view, currentBinName, terms);

  return (
    <div className="bg-background relative flow-root min-h-[100dvh] overflow-x-clip">
      <a
        href="#main-content"
        className="focus:bg-background focus:text-foreground focus:ring-ring sr-only focus:not-sr-only focus:fixed focus:start-4 focus:top-4 focus:z-50 focus:rounded-lg focus:px-4 focus:py-2 focus:text-sm focus:font-medium focus:ring-2 focus:outline-none"
      >
        Skip to content
      </a>

      {/* Ambient top glow matching Silo AdminLayout */}
      <div className="from-primary/6 pointer-events-none fixed inset-x-0 top-0 z-0 h-40 bg-gradient-to-b to-transparent blur-3xl" />

      {/* Desktop fixed 240px sidebar */}
      <div className="hidden lg:block">
        <BinsSidebar
          bootstrap={bootstrap}
          view={view}
          selectedBinId={selectedBinId}
          binOverview={binOverview}
          rememberedFamilySection={rememberedFamilySection}
          rememberedSettingsSection={rememberedSettingsSection}
          onSelectView={onSelectView}
          onSelectBin={onSelectBin}
        />
      </div>

      {/* Mobile sticky glass header + Sheet drawer */}
      <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
        <div className="glass-dark border-border/70 sticky top-3 z-30 mx-3 mt-3 flex items-center justify-between gap-2 rounded-2xl border px-3 py-2.5 lg:hidden">
          <div className="flex min-w-0 items-center gap-2">
            <SheetTrigger asChild>
              <button
                type="button"
                className="text-muted-foreground hover:text-foreground hover:bg-accent/60 focus-visible:ring-ring/60 flex h-10 w-10 shrink-0 items-center justify-center rounded-xl transition-all focus-visible:ring-[3px] focus-visible:outline-none"
                aria-label="Open navigation"
              >
                <Menu className="h-5 w-5" />
              </button>
            </SheetTrigger>
            <div className="text-primary border-border/70 bg-surface flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border">
              <Boxes className="h-4 w-4" />
            </div>
            <div className="min-w-0">
              <span className="text-muted-foreground block text-[0.625rem] leading-none font-semibold tracking-[0.16em] uppercase">
                Silo {terms.group_plural}
              </span>
              <span className="block truncate text-[0.9375rem] leading-normal font-extrabold tracking-tight">
                {mobileTitle}
              </span>
            </div>
          </div>
          <NotificationBell
            compact
            binId={view.surface === "manager" ? view.binId : undefined}
            onOpenBinApprovals={(bid) =>
              onSelectView({ surface: "manager", binId: bid, section: "requests" })
            }
          />
        </div>

        <SheetContent
          side="left"
          showCloseButton={false}
          className="w-[300px] max-w-[calc(100vw-3rem)] gap-0 border-e-0 p-0 sm:max-w-[300px]"
        >
          <SheetHeader className="sr-only">
            <SheetTitle>Silo Bins Navigation</SheetTitle>
          </SheetHeader>
          <SheetClose asChild>
            <button
              type="button"
              aria-label="Close navigation"
              className="text-muted-foreground hover:text-foreground hover:bg-accent focus-visible:ring-ring/60 absolute end-3 top-3 z-10 flex h-10 w-10 items-center justify-center rounded-xl transition-colors focus-visible:ring-[3px] focus-visible:outline-none"
            >
              <X className="h-5 w-5" aria-hidden="true" />
            </button>
          </SheetClose>
          <BinsSidebar
            embedded
            bootstrap={bootstrap}
            view={view}
            selectedBinId={selectedBinId}
            binOverview={binOverview}
            rememberedFamilySection={rememberedFamilySection}
            rememberedSettingsSection={rememberedSettingsSection}
            onSelectView={onSelectView}
            onSelectBin={onSelectBin}
            onNavigate={() => setMobileOpen(false)}
          />
        </SheetContent>
      </Sheet>

      {/* Main content area */}
      <main
        id="main-content"
        tabIndex={-1}
        className="relative z-10 min-h-screen min-w-0 scroll-mt-24 px-(--page-gutter) pt-5 pb-10 [--page-gutter:1rem] sm:[--page-gutter:1.5rem] lg:ms-[240px] lg:scroll-mt-0 lg:pt-8 lg:pb-12 lg:[--page-gutter:2rem] xl:[--page-gutter:2.5rem]"
      >
        <div className="mb-3 hidden justify-end lg:flex">
          <NotificationBell
            binId={view.surface === "manager" ? view.binId : undefined}
            onOpenBinApprovals={(bid) =>
              onSelectView({ surface: "manager", binId: bid, section: "requests" })
            }
          />
        </div>
        <PageFrame>{children}</PageFrame>
      </main>
    </div>
  );
}
