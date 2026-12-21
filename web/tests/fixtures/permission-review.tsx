import { useState } from "react";
import { TitleUnlockRecoveryPanel } from "../../src/surfaces/TitleUnlockRecoveryPanel";
import { createRoot } from "react-dom/client";
import { api } from "../../src/api";
import { CapabilitiesProvider } from "../../src/lib/capabilities";
import { OwnerHealthPanel } from "../../src/surfaces/OwnerHealthPanel";
import { BinTimeControlsTab } from "../../src/surfaces/bin/BinTimeControlsTab";
import type { ServerCapabilities, BinOverview } from "../../src/types";
import "../../src/app.css";

const params = new URLSearchParams(location.search);
const visibility = params.get("visibility") === "1";
const scopes = [
  "admin:users",
  "admin:access-groups:read",
  "admin:access-groups:subgroups",
  "admin:users:profiles",
  "admin:users:collections",
  "admin:users:sections",
  "admin:users:catalog:read",
  "admin:invitations",
  "admin:requests:moderate",
  "admin:monitor:read",
  "admin:sessions:summary:read",
  "admin:sessions:control",
];
const caps: ServerCapabilities = {
  checked: true,
  source: "host_grants",
  users: true,
  access_groups_read: true,
  profiles: false,
  collections: false,
  home_sections: false,
  catalog_read: true,
  subgroups: true,
  invitations: false,
  requests_moderate: false,
  monitor_read: visibility,
  sessions_summary: visibility,
  sessions_control: true,
  scope_items: scopes.map((scope, i) => ({
    scope,
    required: i < 2,
    explicit_granted: i < 3 || scope === "admin:sessions:control" || scope === "admin:users:catalog:read" || (visibility && scope === "admin:monitor:read"),
    effective_via: visibility && scope === "admin:sessions:summary:read" ? ["admin:monitor:read"] : [],
    granted:
      i < 3 ||
      scope === "admin:sessions:control" ||
      scope === "admin:users:catalog:read" ||
      (visibility && (scope === "admin:monitor:read" || scope === "admin:sessions:summary:read")),
    summary: scope,
    affected_features: [],
  })),
};
api.bootstrap = async () => ({ server_capabilities: caps }) as never;
api.getBinTimeControls = async () =>
  ({
    rules: [],
    summary: { active_rules: 1, enforcement_interval_seconds: 30 },
  }) as never;
api.getBinTimeBank = async () =>
  ({ config: { enabled: false }, members: [] }) as never;
api.listFamilyRoutines = async () => [];
api.listRoutineExceptions = async () => [];
const overview = {
  bin: { id: "bin-1", name: "Example Bin" },
  members: [],
  sub_groups: [],
  viewer_role: "manager",
  read_only_profile: false,
} as unknown as BinOverview;
function Fixture() {
  const [currentCaps, setCaps] = useState(caps);
  const [pending, setPending] = useState(true);
  const recovery = { active_count: 0, pending_count: pending ? 1 : 0, items: pending ? [{ pass_id: "pass-1", bin_id: "bin-1", username: "Example member", profile_name: "Example profile", title_name: "Example title", expires_at: "2026-12-20T00:00:00Z", pending_cleanup: true }] : [] };
  api.retryTitleUnlockCleanup = async () => { setPending(false); return {} as never; };
  return <CapabilitiesProvider initial={currentCaps}>
    <main className="mx-auto max-w-5xl p-4">
      {params.has("recovery") ? <>
        <button onClick={() => setCaps({...currentCaps, profiles: true})}>Simulate restored profile grant</button>
        <TitleUnlockRecoveryPanel recovery={recovery} onRefresh={async () => {}} />
      </> : params.has("schedule") ? (
        <BinTimeControlsTab overview={overview} onRefreshOverview={async () => {}} />
      ) : (
        <OwnerHealthPanel health={null} notices={[]} supportReports={[]} bins={[]} onRefresh={async () => {}} />
      )}
    </main>
  </CapabilitiesProvider>;
}
createRoot(document.getElementById("root")!).render(<Fixture />);
