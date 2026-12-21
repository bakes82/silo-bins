import { KeyRound, ShieldAlert } from "lucide-react";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

import { api, onPermissionDenied } from "@/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import type { ServerCapabilities } from "@/types";

export type CapabilityFlag =
  | "users"
  | "profiles"
  | "collections"
  | "home_sections"
  | "catalog_read"
  | "subgroups"
  | "invitations"
  | "requests_moderate"
  | "monitor_read"
  | "sessions_summary"
  | "sessions_control"
  | "time_controls";

export const DEFAULT_SERVER_CAPABILITIES: ServerCapabilities = {
  checked: false,
  checked_at: null,
  source: "",
  scopes: null,
  probe_errors: null,
  access_groups_read: true,
  users: true,
  profiles: true,
  collections: true,
  home_sections: true,
  catalog_read: true,
  subgroups: true,
  invitations: true,
  requests_moderate: true,
  monitor_read: true,
  sessions_summary: true,
  sessions_control: true,
  time_controls: true,
  scope_items: [],
};

function normalizeCapabilities(raw?: ServerCapabilities | null): ServerCapabilities {
  if (!raw || !raw.checked) {
    return DEFAULT_SERVER_CAPABILITIES;
  }
  return {
    checked: true,
    checked_at: raw.checked_at ?? null,
    source: raw.source ?? "",
    rate_tier: raw.rate_tier,
    scopes: raw.scopes ?? null,
    probe_errors: raw.probe_errors ?? null,
    access_groups_read: Boolean(raw.access_groups_read),
    users: Boolean(raw.users),
    profiles: Boolean(raw.profiles),
    collections: Boolean(raw.collections),
    home_sections: Boolean(raw.home_sections),
    catalog_read: Boolean(raw.catalog_read),
    subgroups: Boolean(raw.subgroups),
    invitations: Boolean(raw.invitations),
    requests_moderate: Boolean(raw.requests_moderate),
    monitor_read: Boolean(raw.monitor_read),
    sessions_summary: Boolean(raw.sessions_summary || raw.monitor_read),
    sessions_control: Boolean(raw.sessions_control),
    time_controls: Boolean(raw.sessions_control && (raw.sessions_summary || raw.monitor_read)),
    scope_items: raw.scope_items ?? [],
  };
}

export interface CapabilitiesContextValue {
  capabilities: ServerCapabilities;
  setCapabilities: (next: ServerCapabilities | null | undefined) => void;
  hasCap: (flag: CapabilityFlag) => boolean;
}

const CapabilitiesContext = createContext<CapabilitiesContextValue>({
  capabilities: DEFAULT_SERVER_CAPABILITIES,
  setCapabilities: () => {},
  hasCap: () => true,
});

interface CapabilitiesProviderProps {
  initial?: ServerCapabilities | null;
  children: ReactNode;
}

export function CapabilitiesProvider({ initial, children }: CapabilitiesProviderProps) {
  const [capabilities, setCapabilitiesState] = useState<ServerCapabilities>(() =>
    normalizeCapabilities(initial),
  );

  const revision = useRef(0);
  const setCapabilities = useCallback((next: ServerCapabilities | null | undefined) => {
    revision.current++;
    setCapabilitiesState((previous) => {
      // Failed or older background reads must not undo a newer explicit review.
      if (previous.checked && !next?.checked) return previous;
      const previousTime = Date.parse(previous.checked_at ?? "");
      const nextTime = Date.parse(next?.checked_at ?? "");
      if (Number.isFinite(previousTime) && Number.isFinite(nextTime) && nextTime < previousTime)
        return previous;
      return normalizeCapabilities(next);
    });
  }, []);

  useEffect(() => {
    if (initial !== undefined) setCapabilities(initial);
  }, [initial, setCapabilities]);

  useEffect(() => {
    let disposed = false;
    let inFlight: AbortController | null = null;
    let lastDeniedRefresh = -Infinity;
    const refresh = async () => {
      if (disposed || inFlight) return;
      const controller = new AbortController();
      inFlight = controller;
      const startedAtRevision = revision.current;
      const timeout = window.setTimeout(() => controller.abort(), 15_000);
      try {
        const data = await api.bootstrap({ signal: controller.signal });
        if (!disposed && !controller.signal.aborted && revision.current === startedAtRevision) {
          setCapabilities(data.server_capabilities);
        }
      } catch {
        // Preserve the last checked snapshot on transient transport failure.
        // Session expiry still propagates through apiFetch's global listener.
      } finally {
        window.clearTimeout(timeout);
        inFlight = null;
      }
    };
    const refreshVisible = () => {
      if (document.visibilityState === "visible") void refresh();
    };
    const unsubscribe = onPermissionDenied(() => {
      // Several requests can fail together, including requests made when a
      // changed capability snapshot rerenders a feature. Bound that feedback.
      if (Date.now() - lastDeniedRefresh < 5_000) return;
      lastDeniedRefresh = Date.now();
      void refresh();
    });
    const poll = window.setInterval(refreshVisible, 60_000);
    window.addEventListener("focus", refreshVisible);
    document.addEventListener("visibilitychange", refreshVisible);
    return () => {
      disposed = true;
      inFlight?.abort();
      window.clearInterval(poll);
      window.removeEventListener("focus", refreshVisible);
      document.removeEventListener("visibilitychange", refreshVisible);
      unsubscribe();
    };
  }, [setCapabilities]);

  const hasCap = useCallback(
    (flag: CapabilityFlag) => {
      if (!capabilities.checked) return true;
      return Boolean(capabilities[flag]);
    },
    [capabilities],
  );

  const value = useMemo<CapabilitiesContextValue>(
    () => ({
      capabilities,
      setCapabilities,
      hasCap,
    }),
    [capabilities, setCapabilities, hasCap],
  );

  return <CapabilitiesContext.Provider value={value}>{children}</CapabilitiesContext.Provider>;
}

export function useServerCapabilities(): CapabilitiesContextValue {
  return useContext(CapabilitiesContext);
}

interface ScopeUnavailableCardProps {
  scope: string;
  featureLabel: string;
  isAdmin?: boolean;
  onOpenOwnerHealth?: () => void;
  description?: string;
}

export function ScopeUnavailableCard({
  scope,
  featureLabel,
  isAdmin = false,
  onOpenOwnerHealth,
  description,
}: ScopeUnavailableCardProps) {
  return (
    <Card role="status" className="border-warning/35 bg-warning/[0.04]">
      <CardHeader className="pb-3">
        <div className="flex flex-wrap items-center gap-2">
          <div className="border-warning/35 bg-warning/10 text-warning-label flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border">
            <ShieldAlert className="h-4 w-4" />
          </div>
          <div className="min-w-0 space-y-0.5">
            <CardTitle className="flex flex-wrap items-center gap-2 text-base">
              <span>{featureLabel} is unavailable</span>
              <Badge variant="warning" className="font-mono text-[0.68rem]">
                {scope}
              </Badge>
            </CardTitle>
            <CardDescription>
              {description ||
                `Bins does not currently have the ${scope} permission required for ${featureLabel}.`}
            </CardDescription>
          </div>
        </div>
      </CardHeader>
      <CardContent className="flex flex-wrap items-center justify-between gap-3 pt-0 text-xs">
        <p className="text-muted-foreground max-w-2xl leading-relaxed">
          {isAdmin
            ? `To enable ${featureLabel}, approve the ${scope} permission in Admin → Plugins → Silo Bins, then click Re-check Scopes in Service Health & Notices.`
            : `Ask your server administrator to approve the ${scope} permission for Silo Bins if you need ${featureLabel}.`}
        </p>
        {isAdmin && (
          <div className="flex flex-wrap items-center gap-2">
            {onOpenOwnerHealth && (
              <Button type="button" size="sm" variant="default" onClick={onOpenOwnerHealth}>
                <KeyRound className="h-3.5 w-3.5" />
                View Permissions
              </Button>
            )}
            <Button type="button" size="sm" variant="outline" asChild>
              <a href="/admin/plugins">Open Silo Plugins</a>
            </Button>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
