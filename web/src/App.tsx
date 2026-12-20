import { useCallback, useEffect, useState } from "react";

import { api, getErrorMessage, onSessionExpired, SessionExpiredError, startSessionHeartbeat } from "@/api";
import { BinsShell } from "@/components/BinsShell";
import {
  ErrorBanner,
  LoadingView,
  NoAccessScreen,
  SessionExpiredScreen,
  UnconfiguredScreen,
} from "@/components/StateScreens";
import { Toaster } from "@/components/ui/sonner";
import { CapabilitiesProvider } from "@/lib/capabilities";
import { TerminologyProvider } from "@/lib/terminology";
import {
  isFamilySection,
  isSettingsSection,
  parseHash,
  serializeHash,
  type FamilySubSection,
  type NavView,
  type SettingsSubSection,
} from "@/navigation";
import { MemberHub } from "@/surfaces/MemberHub";
import { OwnerSetup } from "@/surfaces/OwnerSetup";
import { BinConsole } from "@/surfaces/bin/BinConsole";
import type { BootstrapResponse, BinOverview } from "@/types";

function resolveInitialView(boot: BootstrapResponse): NavView | null {
  const managedBins = boot.managed_bins ?? [];
  const hashed = parseHash(window.location.hash);

  if (hashed) {
    if (hashed.surface === "owner" && boot.viewer.admin) return hashed;
    if (
      hashed.surface === "manager" &&
      managedBins.some((p) => p.id === hashed.binId)
    ) {
      return hashed;
    }
    if (hashed.surface === "member" && boot.member_bin) return hashed;
  }

  if (window.location.pathname.endsWith("/owner") && boot.viewer.admin) {
    return { surface: "owner", section: "bins" };
  }

  switch (boot.default_mode) {
    case "owner":
      return { surface: "owner", section: "bins" };
    case "manager":
      if (managedBins.length > 0) {
        return { surface: "manager", binId: managedBins[0].id, section: "overview" };
      }
      break;
    case "member":
      if (boot.member_bin) return { surface: "member" };
      break;
  }

  if (boot.viewer.admin) return { surface: "owner", section: "bins" };
  if (managedBins.length > 0) {
    return { surface: "manager", binId: managedBins[0].id, section: "overview" };
  }
  if (boot.member_bin) return { surface: "member" };
  return null;
}

export function App() {
  const [bootstrap, setBootstrap] = useState<BootstrapResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [sessionExpired, setSessionExpired] = useState(false);

  const [view, setView] = useState<NavView | null>(null);
  const [selectedBinId, setSelectedBinId] = useState("");
  const [binOverview, setBinOverview] = useState<BinOverview | null>(null);
  const [lastFamilyByBin, setLastFamilyByBin] = useState<Record<string, FamilySubSection>>({});
  const [lastSettingsByBin, setLastSettingsByBin] = useState<Record<string, SettingsSubSection>>(
    {},
  );
  const [pendingOwnerTab, setPendingOwnerTab] = useState<"health" | undefined>(undefined);

  const rememberSubSection = useCallback((next: NavView) => {
    if (next.surface !== "manager") return;
    const { binId, section } = next;
    if (isFamilySection(section)) {
      setLastFamilyByBin((prev) => (prev[binId] === section ? prev : { ...prev, [binId]: section }));
    } else if (isSettingsSection(section)) {
      setLastSettingsByBin((prev) =>
        prev[binId] === section ? prev : { ...prev, [binId]: section },
      );
    }
  }, []);

  // Subscribe to global 401 session expiration
  useEffect(() => {
    return onSessionExpired(() => setSessionExpired(true));
  }, []);

  // Keep 2-minute session keepalive heartbeat active only while session is valid
  useEffect(() => {
    if (sessionExpired) return;
    return startSessionHeartbeat();
  }, [sessionExpired]);

  const loadBootstrap = useCallback(async (isInitial = false) => {
    if (isInitial) setLoading(true);
    setError(null);
    try {
      const data = await api.bootstrap();
      setBootstrap(data);
      const managed = data.managed_bins ?? [];
      setSelectedBinId((prev) =>
        prev && managed.some((p) => p.id === prev) ? prev : managed[0]?.id ?? "",
      );
      setView((prev) => {
        if (!isInitial && prev) {
          if (prev.surface === "manager" && !managed.some((p) => p.id === prev.binId)) {
            const fallback = resolveInitialView(data);
            if (fallback) rememberSubSection(fallback);
            return fallback;
          }
          return prev;
        }
        const initial = resolveInitialView(data);
        if (initial) rememberSubSection(initial);
        return initial;
      });
    } catch (err) {
      if (err instanceof SessionExpiredError) {
        setSessionExpired(true);
      } else {
        setError(getErrorMessage(err, "Failed to initialize Silo Bins."));
      }
    } finally {
      if (isInitial) setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadBootstrap(true);
  }, [loadBootstrap]);

  // Sync URL hash (keeps pathname intact so ./assets/* always loads cleanly)
  // Using pushState preserves browser Back/Forward across everyday destinations & sub-tabs.
  const navigate = useCallback(
    (next: NavView) => {
      setView(next);
      rememberSubSection(next);
      if (next.surface === "manager") {
        setSelectedBinId(next.binId);
      }
      const targetHash = serializeHash(next);
      if (window.location.hash !== targetHash) {
        window.history.pushState(null, "", targetHash);
      }
      window.scrollTo({ top: 0, behavior: "instant" });
    },
    [rememberSubSection],
  );

  useEffect(() => {
    const syncFromHash = () => {
      if (!bootstrap) return;
      const parsed = parseHash(window.location.hash);
      if (!parsed) return;
      const managed = bootstrap.managed_bins ?? [];
      if (parsed.surface === "owner" && bootstrap.viewer.admin) {
        setView(parsed);
      } else if (parsed.surface === "member" && bootstrap.member_bin) {
        setView(parsed);
      } else if (parsed.surface === "manager" && managed.some((p) => p.id === parsed.binId)) {
        setSelectedBinId(parsed.binId);
        rememberSubSection(parsed);
        setView(parsed);
      }
    };
    window.addEventListener("hashchange", syncFromHash);
    window.addEventListener("popstate", syncFromHash);
    return () => {
      window.removeEventListener("hashchange", syncFromHash);
      window.removeEventListener("popstate", syncFromHash);
    };
  }, [bootstrap, rememberSubSection]);

  const isViewingSelectedBin = view?.surface === "manager" && view.binId === selectedBinId;

  // Warm active Bin overview in background so sidebar badges stay accurate even from Owner Setup
  useEffect(() => {
    if (!bootstrap?.configured || !selectedBinId) {
      setBinOverview(null);
      return;
    }
    if (isViewingSelectedBin) return;
    const controller = new AbortController();
    api
      .getBinOverview(selectedBinId, { signal: controller.signal })
      .then((ov) => {
        if (!controller.signal.aborted) setBinOverview(ov);
      })
      .catch(() => {
        // Ignore background prefetch errors & aborts
      });
    return () => {
      controller.abort();
    };
  }, [bootstrap?.configured, selectedBinId, isViewingSelectedBin]);

  if (sessionExpired) {
    return (
      <>
        <SessionExpiredScreen isAdmin={bootstrap?.viewer.admin} />
        <Toaster />
      </>
    );
  }

  if (loading && !bootstrap) {
    return (
      <div className="bg-background flex min-h-[100dvh] items-center justify-center">
        <LoadingView label="Starting Silo Bins..." />
        <Toaster />
      </div>
    );
  }

  if (!bootstrap) {
    return (
      <div className="bg-background flex min-h-[100dvh] items-center justify-center p-6">
        <div className="w-full max-w-lg">
          <ErrorBanner
            message={error || "Unable to connect to Silo Bins."}
            onRetry={() => void loadBootstrap(true)}
          />
        </div>
        <Toaster />
      </div>
    );
  }

  if (!bootstrap.configured) {
    return (
      <div className="bg-background min-h-[100dvh] px-4 py-8">
        <UnconfiguredScreen isAdmin={bootstrap.viewer.admin} />
        <Toaster />
      </div>
    );
  }

  if (!view) {
    return (
      <div className="bg-background min-h-[100dvh] px-4 py-8">
        <NoAccessScreen username={bootstrap.viewer.username} />
        <Toaster />
      </div>
    );
  }

  return (
    <CapabilitiesProvider initial={bootstrap.server_capabilities}>
      <TerminologyProvider initial={bootstrap.terminology}>
        <BinsShell
          bootstrap={bootstrap}
          view={view}
          selectedBinId={selectedBinId}
          binOverview={binOverview}
          rememberedFamilySection={lastFamilyByBin[selectedBinId] ?? "members"}
          rememberedSettingsSection={lastSettingsByBin[selectedBinId] ?? "collections"}
          onSelectView={navigate}
          onSelectBin={setSelectedBinId}
        >
          {view.surface === "owner" && (
            <OwnerSetup
              section={view.section}
              initialTab={pendingOwnerTab}
              onConsumeInitialTab={() => setPendingOwnerTab(undefined)}
              onManageBin={(binId) =>
                navigate({ surface: "manager", binId, section: "overview" })
              }
              onBinsMutated={() => loadBootstrap(false)}
            />
          )}

          {view.surface === "manager" && (
            <BinConsole
              binId={view.binId}
              section={view.section}
              viewer={bootstrap.viewer}
              onOverviewLoaded={setBinOverview}
              onNavigateSection={(sec) =>
                navigate({ surface: "manager", binId: view.binId, section: sec })
              }
              onOpenOwnerHealth={
                bootstrap.viewer.admin
                  ? () => {
                      setPendingOwnerTab("health");
                      navigate({ surface: "owner", section: "bins" });
                    }
                  : undefined
              }
            />
          )}

          {view.surface === "member" && <MemberHub viewer={bootstrap.viewer} />}
        </BinsShell>
        <Toaster />
      </TerminologyProvider>
    </CapabilitiesProvider>
  );
}

export default App;
