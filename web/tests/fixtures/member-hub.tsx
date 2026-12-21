import { useLayoutEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { api } from "../../src/api";
import { CapabilitiesProvider, DEFAULT_SERVER_CAPABILITIES } from "../../src/lib/capabilities";
import { MemberHub } from "../../src/surfaces/MemberHub";
import type { MyBinStatusView } from "../../src/types";

const state = {
  catalogAccess: false,
  statusCalls: 0,
  libraryCalls: 0,
  committedText: "",
  selectedProfile: "Emma",
};
Object.assign(window, { regression: state });

api.getMyBinStatus = async () => {
  state.statusCalls++;
  return {
    bin: { id: "test", name: "Test Bin" },
    member: { id: "2", username: "parent", effective_policy: {} },
    profile_id: state.selectedProfile,
    profile_name: state.selectedProfile,
    manager_names: [],
    sub_group_name: "",
    is_primary_profile: false,
    new_this_week: state.catalogAccess
      ? [{ content_id: "new-arrival", title: "Newly Granted Harvest", type: "movie" }]
      : [],
    is_child_profile: true,
    quick_actions: { can_ask_extra_time: true },
    // Only the fields consumed by this component scenario are populated.
  } as unknown as MyBinStatusView;
};
api.getMyBinLibrary = async () => {
  state.libraryCalls++;
  throw new Error("Library temporarily offline");
};

function Fixture() {
  const [profile, setProfile] = useState("Emma");
  const [capabilities, setCapabilities] = useState({
    ...DEFAULT_SERVER_CAPABILITIES,
    checked: true,
    catalog_read: false,
    profiles: false,
  });
  useLayoutEffect(() => {
    // Capture the committed DOM before passive effects could erase another
    // profile's data. Checking only the settled screen misses a stale frame.
    state.committedText = document.querySelector("#root")!.textContent!;
  }, [profile]);
  Object.assign(window, {
    enableCatalog() {
      state.catalogAccess = true;
      setCapabilities((previous) => ({ ...previous, catalog_read: true }));
    },
    switchProfile() {
      state.selectedProfile = "Leo";
      flushSync(() => setProfile("Leo"));
      return state.committedText;
    },
  });
  return (
    <CapabilitiesProvider initial={capabilities}>
      <MemberHub
        viewer={{
          user_id: 2,
          username: "parent",
          profile_id: profile,
          profile_name: profile,
          profile_primary: false,
          admin: false,
          theme: "dark",
          access_group_id: 10,
          parent_access_group_id: 0,
        }}
      />
    </CapabilitiesProvider>
  );
}
createRoot(document.getElementById("root")!).render(<Fixture />);
