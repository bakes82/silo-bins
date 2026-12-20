// Real application components with fictional, local-only data for public screenshots.
// Reuse the existing complete API fixture; override before React's first render.
import "./scope-gating";
import "../../src/fonts.css";
import "../../src/app.css";
import { api } from "../../src/api";
import { DEFAULT_SERVER_CAPABILITIES } from "../../src/lib/capabilities";
import type { HouseholdPersonCard } from "../../src/types";

const bootstrap = api.bootstrap;
api.bootstrap = async () => {
  const data = await bootstrap();
  return { ...data, server_capabilities: { ...DEFAULT_SERVER_CAPABILITIES, checked: true },
    managed_bins: (data.managed_bins ?? []).map(bin => ({ ...bin, member_count: 3, description: "A place for the whole household." })),
    viewer: { ...data.viewer, username: "Alex", profile_name: "Alex" } };
};
const overview = api.getBinOverview;
api.getBinOverview = async (...args) => {
  const data = await overview(...args);
  const member = data.members?.[0];
  if (!member) throw new Error("Showcase requires the base fixture's sample member.");
  return { ...data, bin: { ...data.bin, description: "A place for the whole household.", member_count: 3 },
    members: ["family", "sarah", "david"].map((username, i) => ({ ...member, id: String(i + 2), username, email: `${username}@example.com` })) };
};
const household = api.getHouseholdSummary;
api.getHouseholdSummary = async (...args) => {
  const data = await household(...args);
  const people = [
    { user_id: 2, profile_id: "emma", display_name: "Emma", is_child: true, sub_bin_name: "Kids Bay", title: "The Lantern Trail", device: "Living Room TV", remaining: 45 },
    { user_id: 2, profile_id: "leo", display_name: "Leo", is_child: true, sub_bin_name: "Kids Bay", title: "", device: "", remaining: 30 },
    { user_id: 3, profile_id: "sarah", display_name: "Sarah", is_child: false, sub_bin_name: "", title: "Coast to Coast", device: "Sarah’s Tablet", remaining: 120 },
    { user_id: 4, profile_id: "david", display_name: "David", is_child: false, sub_bin_name: "", title: "", device: "", remaining: 90 },
  ].map((p): HouseholdPersonCard => ({
    target_key: `${p.user_id}:${p.profile_id}`, user_id: p.user_id, username: p.display_name.toLowerCase(),
    profile_id: p.profile_id, profile_name: p.display_name, display_name: p.display_name,
    is_child: p.is_child, is_primary_profile: !p.is_child, account_role: p.is_child ? "member" : "manager",
    account_enabled: true, shared_account: p.is_child, sub_bin_name: p.sub_bin_name,
    watching: p.title ? [{ session_id: `demo-${p.profile_id}`, title: p.title, device_name: p.device, state: "playing", is_transcoding: false, controllable: true }] : [],
    today_bonus_minutes: p.profile_id === "emma" ? 15 : 0, has_time_rules: true,
    can_quick_grant_time: true, can_quick_pause: true, can_stop_live: true,
    effective_policy: { version: 1, status: "allowed", reason_code: "allowed", headline: `${p.remaining} minutes of watch time left`,
      detail: "Gate Hours open until 8:00 PM", evaluated_at: "2026-12-20T18:00:00Z", timezone: "America/New_York", freshness: "live",
      remaining_minutes: p.remaining, extra_time_helps: true, next_action: "none", applicable_rule_count: 1, correlation_id: "showcase" },
  }));
  return { ...data, people, observed_at: new Date().toISOString(), capabilities: { ...data.capabilities, can_stop_streams: true },
    capacity: { ...data.capacity, active_streams: 2, member_count: 3 },
  };
};
const checklist = api.getBinSetupChecklist;
api.getBinSetupChecklist = async (...args) => ({ ...await checklist(...args), dismissed: true, ready: true, completed_steps: 4 });
api.listBinMemberProfiles = async () => [
  { key: "2:emma", user_id: 2, username: "family", profile_id: "emma", profile_name: "Emma", is_child: true, max_content_rating: "PG", is_primary: false, group_id: 10, group_name: "Oakwood" },
  { key: "2:leo", user_id: 2, username: "family", profile_id: "leo", profile_name: "Leo", is_child: true, max_content_rating: "PG", is_primary: false, group_id: 10, group_name: "Oakwood" },
];
api.searchBinCatalog = async () => [{ content_id: "demo-film", title: "The Lantern Trail", type: "movie", content_rating: "PG-13", year: 2026 }];
api.previewMovieNight = async (_, input) => ({
  media_item_id: "demo-film", media_title: "The Lantern Trail", media_type: "movie", content_rating: "PG-13",
  ends_at: "2026-12-20T22:00:00Z", ends_at_label: "Tonight, 9:00 PM", timezone: "America/New_York", unlock_title: !!input.unlock_title,
  summary: "A movie night for Emma and Leo, until 9:00 PM.", distinction_note: "Only this title. Only the selected profiles. Permanent rules stay in place.",
  recipients: input.targets.map(t => ({ user_id: t.user_id, username: "family", profile_id: t.profile_id,
    profile_name: t.profile_id === "emma" ? "Emma" : "Leo", display_name: t.profile_id === "emma" ? "Emma" : "Leo", is_child: true,
    included: true, time_restriction: "Relaxes Gate Hours for this title until 9:00 PM", needs_title_unlock: true, already_permitted: false,
    title_access_effect: "Temporarily unlocks this title until 9:00 PM" })),
});
