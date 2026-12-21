import { createRoot } from "react-dom/client";
import { api, apiFetch } from "../../src/api";
import {
  CapabilitiesProvider,
  DEFAULT_SERVER_CAPABILITIES,
  useServerCapabilities,
} from "../../src/lib/capabilities";
import { MemberHomeSection } from "../../src/surfaces/member/MemberHomeSection";
import type { BootstrapResponse, MyBinStatusView } from "../../src/types";
import "../../src/app.css";

const initial = {
  ...DEFAULT_SERVER_CAPABILITIES,
  checked: true,
  checked_at: "2026-12-21T12:00:00Z",
  catalog_read: true,
  profiles: false,
};
const state = { next: initial, calls: 0, hold: false, forbidden: false, release: () => {} };
api.bootstrap = async () => {
  state.calls++;
  const snapshot = { ...state.next };
  if (state.forbidden) return apiFetch<BootstrapResponse>("/api/bootstrap");
  if (state.hold)
    await new Promise<void>((resolve) => {
      state.release = resolve;
    });
  return { server_capabilities: snapshot } as BootstrapResponse;
};
const noop = () => {};
const status = {
  bin: { id: "fixture", name: "Fixture Bin" },
  quick_actions: { can_ask_title_pass: true },
  new_this_week: [
    { content_id: "fixture-film", title: "The Synthetic Garden", type: "movie", year: 2026 },
  ],
} as unknown as MyBinStatusView;
function Fixture() {
  const { hasCap, setCapabilities } = useServerCapabilities();
  Object.assign(window, {
    capabilityFixture: {
      state,
      setCapabilities,
      forbiddenRequest: () =>
        apiFetch("/api/fixture-denied", { method: "POST", body: {} }).catch(() => {}),
    },
  });
  return (
    <main className="mx-auto max-w-3xl p-6">
      <output data-testid="catalog">{String(hasCap("catalog_read"))}</output>
      <MemberHomeSection
        status={status}
        redeemingBank={false}
        completingOnboarding={false}
        onAskExtraTime={noop}
        onAskTitlePass={noop}
        onQuickRedeemBank={noop}
        onOpenRequestsTab={noop}
        onOpenDevicesTab={noop}
        onOpenLibraryTab={noop}
        onCompleteOnboarding={noop}
        onRefresh={noop}
        refreshing={false}
      />
    </main>
  );
}
createRoot(document.getElementById("root")!).render(
  <CapabilitiesProvider initial={initial}>
    <Fixture />
  </CapabilitiesProvider>,
);
