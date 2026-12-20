import { useLayoutEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { api } from "../../src/api";
import { MemberHub } from "../../src/surfaces/MemberHub";
import type { MyBinStatusView } from "../../src/types";

const state = { libraryCalls: 0, committedText: "", selectedProfile: "Emma" };
Object.assign(window, { regression: state });

api.getMyBinStatus = async () => ({
  bin: { id: "test", name: "Test Bin" },
  member: { id: "2", username: "parent", effective_policy: {} },
  profile_id: state.selectedProfile,
  profile_name: state.selectedProfile,
  manager_names: [], sub_group_name: "", is_primary_profile: false,
  is_child_profile: true, quick_actions: { can_ask_extra_time: true },
// Only the fields consumed by this component scenario are populated.
} as unknown as MyBinStatusView);
api.getMyBinLibrary = async () => {
  state.libraryCalls++;
  throw new Error("Library temporarily offline");
};

function Fixture() {
  const [profile, setProfile] = useState("Emma");
  useLayoutEffect(() => {
    // Capture the committed DOM before passive effects could erase another
    // profile's data. Checking only the settled screen misses a stale frame.
    state.committedText = document.querySelector("#root")!.textContent!;
  }, [profile]);
  Object.assign(window, {
    switchProfile() {
      state.selectedProfile = "Leo";
      flushSync(() => setProfile("Leo"));
      return state.committedText;
    },
  });
  return <MemberHub viewer={{ user_id: 2, username: "parent", profile_id: profile, profile_name: profile, profile_primary: false, admin: false, theme: "dark", access_group_id: 10, parent_access_group_id: 0 }} />;
}
createRoot(document.getElementById("root")!).render(<Fixture />);
