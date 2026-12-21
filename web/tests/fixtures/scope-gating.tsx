import { createRoot } from "react-dom/client";
import { api } from "../../src/api";
import { App } from "../../src/App";
import type {
  BinOverview,
  BinSetupChecklistView,
  BinWebhooksView,
  BootstrapResponse,
  HouseholdActivityFeedView,
  HouseholdInboxView,
  HouseholdSummary,
  OwnerOverview,
  ServerCapabilities,
  ServiceHealthSummary,
} from "../../src/types";

const restrictedCapabilities: ServerCapabilities = {
  checked: true,
  checked_at: "2026-12-20T06:00:00Z",
  source: "endpoint_probe",
  access_groups_read: true,
  users: true,
  profiles: false,
  collections: false,
  home_sections: false,
  catalog_read: false,
  subgroups: false,
  invitations: false,
  requests_moderate: false,
  monitor_read: false,
  sessions_summary: false,
  sessions_control: false,
  scopes: {
    "admin:users": true,
    "admin:users:profiles": false,
    "admin:users:collections": false,
    "admin:users:sections": false,
    "admin:users:catalog:read": false,
    "admin:access-groups:subgroups": false,
    "admin:invitations": false,
    "admin:requests:moderate": false,
    "admin:monitor:read": false,
    "admin:sessions:summary:read": false,
    "admin:sessions:control": false,
  },
  scope_items: [
    {
      scope: "admin:users",
      required: true,
      granted: true,
      summary: "Core Bin membership and policy overrides.",
      affected_features: ["Bin Members"],
    },
    {
      scope: "admin:users:collections",
      required: false,
      granted: false,
      summary: "Share and synchronize Crates across Bin members.",
      affected_features: ["Crates"],
    },
    {
      scope: "admin:requests:moderate",
      required: false,
      granted: false,
      summary: "Approve or decline media requests and view Demand Radar.",
      affected_features: ["Media Requests", "Demand Radar"],
    },
  ],
};

const refreshedCapabilities: ServerCapabilities = {
  ...restrictedCapabilities,
  requests_moderate: true,
  collections: true,
  scopes: {
    ...restrictedCapabilities.scopes,
    "admin:requests:moderate": true,
    "admin:users:collections": true,
  },
  scope_items: [
    {
      scope: "admin:users",
      required: true,
      granted: true,
      summary: "Core Bin membership and policy overrides.",
      affected_features: ["Bin Members"],
    },
    {
      scope: "admin:users:collections",
      required: false,
      granted: true,
      summary: "Share and synchronize Crates across Bin members.",
      affected_features: ["Crates"],
    },
    {
      scope: "admin:requests:moderate",
      required: false,
      granted: true,
      summary: "Approve or decline media requests and view Demand Radar.",
      affected_features: ["Media Requests", "Demand Radar"],
    },
  ],
};

const state = {
  currentCaps: {
    ...restrictedCapabilities,
    sessions_control: new URLSearchParams(location.search).has("control"),
  },
  refreshCalls: 0,
};
Object.assign(window, { scopeGatingState: state });

const binSummary = {
  id: "bin-1",
  name: "Oakwood",
  description: "Main test bin",
  access_group_id: 10,
  access_group_name: "Oakwood Group",
  max_accounts: 8,
  budget_mode: "oversubscribed",
  group_max_streams: 4,
  group_max_transcodes: 2,
  stream_priority: 10,
  group_eviction_policy: "none",
  group_evict_paused_first: false,
  allow_sub_bins: true,
  allow_shared_collections: true,
  allow_home_layout: true,
  allow_stop_streams: true,
  allow_request_moderation: true,
  allow_insights: true,
  auto_apply_home_layout: false,
  manager_user_ids: [1],
  member_count: 2,
  sub_bin_count: 1,
  read_only_profile: false,
};

api.bootstrap = async () =>
  ({
    configured: true,
    viewer: {
      user_id: 1,
      admin: true,
      username: "owner",
      profile_id: "p-owner",
      profile_name: "Owner",
      profile_primary: true,
      theme: "dark",
      access_group_id: 10,
      parent_access_group_id: 0,
    },
    default_mode: "manager",
    managed_bins: [binSummary],
    member_bin: null,
    server_capabilities: state.currentCaps,
  }) as unknown as BootstrapResponse;

api.getOwnerOverview = async () =>
  ({
    bins: [binSummary],
    bin_templates: [],
    top_level_groups: [],
    candidate_users: [],
    recent_audit: [],
    upgrade_radar: [],
    demand_radar: [],
  }) as unknown as OwnerOverview;

api.getOwnerHealth = async () =>
  ({
    overall_status: "healthy",
    observed_at: "2026-12-20T06:00:00Z",
    plugin_version: "0.1.0",
    watchdog: { status: "healthy", running: true, interval_seconds: 30, stale_threshold_seconds: 180 },
    expiry_reconciliation: {
      status: "healthy",
      revert_failed_passes: 0,
      overdue_applying_passes: 0,
      pending_mirror_cleanups: 0,
      pending_guests: 0,
      pending_detached_lifecycles: 0,
    },
    storage: { status: "healthy", audit_write_failures: 0, maintenance_write_failures: 0 },
    upstream_silo: { status: "healthy", configured: true },
    playback_admission: { supported: false, mode: "watchdog_only", note: "Watchdog only." },
    active_notice_count: 0,
    scheduled_notice_count: 0,
    open_support_reports: 0,
    server_capabilities: state.currentCaps,
  }) as unknown as ServiceHealthSummary;

api.refreshOwnerScopes = async () => {
  state.refreshCalls += 1;
  state.currentCaps = refreshedCapabilities;
  return refreshedCapabilities;
};

api.listOwnerMaintenanceNotices = async () => [];
api.listOwnerSupportReports = async () => [];

api.getBinOverview = async () =>
  ({
    bin: { ...binSummary, revision: 1 },
    viewer_role: "admin",
    parent_group: { id: "10", name: "Oakwood Group", group_max_streams: 4, group_max_transcodes: 2, max_streams: 2, max_transcodes: 1, stream_priority: 10, group_eviction_policy: "none" },
    sub_groups: [{ id: "11", name: "Kids Bay", parent_group_id: "10", group_max_streams: 2, group_max_transcodes: 1 }],
    members: [
      { id: "2", username: "maya", email: "maya@example.com", role: "user", enabled: true, is_owner: false, access_group_id: "10", effective_policy: { max_streams: 2, max_transcodes: 1 } },
    ],
    active_streams: 0,
    active_transcodes: 0,
    paused_streams: 0,
    allocated_streams: 2,
    allocated_transcodes: 1,
    full_session_telemetry: false,
    live_sessions: [],
    collections: [],
    pending_requests_count: 0,
    pending_asks_count: 0,
    pending_invites_count: 0,
    active_passes_count: 0,
    recent_audit: [],
    read_only_profile: false,
  }) as unknown as BinOverview;

api.getHouseholdSummary = async () =>
  ({
    bin_id: "bin-1",
    bin_name: "Oakwood",
    bin_revision: 1,
    observed_at: "2026-12-20T06:00:00Z",
    freshness: "live",
    viewer_role: "admin",
    read_only: false,
    capabilities: { can_operate_daily: true, can_manage_structure: true, can_stop_streams: false, finish_episode_supported: false },
    people: [
      {
        target_key: "user:2",
        user_id: 2,
        username: "maya",
        display_name: "Maya",
        is_primary_profile: true,
        is_child: false,
        shared_account: false,
        account_role: "member",
        watching: [],
        today_bonus_minutes: 0,
        can_quick_grant_time: true,
        can_quick_pause: true,
        active_freeze: new URLSearchParams(location.search).has("paused")
          ? { scope: "person", reason: "Test pause" }
          : null,
      },
    ],
    pending_approvals: { pending_count: 0, asks: [], media_requests: [] },
    needs_attention: [],
    capacity: { active_streams: 0, max_streams: 4, active_transcodes: 0, max_transcodes: 2, paused_streams: 0, allocated_streams: 2, allocated_transcodes: 1, member_count: 1, max_accounts: 8, stream_priority: 10, eviction_policy: "none" },
  }) as unknown as HouseholdSummary;

api.getBinSetupChecklist = async (): Promise<BinSetupChecklistView> => ({
  bin_id: "bin-1",
  completed_steps: 1,
  total_steps: 4,
  ready: false,
  dismissed: false,
  no_child_routines_needed: false,
  seat_summary: {
    used_accounts: 1,
    pending_invites: 0,
    enabled_code_uses: 0,
    reserved_seats: 0,
    max_accounts: 8,
    remaining_seats: 7,
    unlimited: false,
  },
  pending_helper_invites: 0,
  adult_count: 1,
  profile_count: 1,
  child_profile_count: 0,
  steps: [],
});

api.getBinActivityFeed = async () =>
  ({
    bin_id: "bin-1",
    events: [],
    has_more: false,
    weekly_summary: {
      total_events: 0,
      extra_time_grants: 0,
      pauses: 0,
      passes_granted: 0,
      requests_decided: 0,
    },
  }) as unknown as HouseholdActivityFeedView;

api.getBinInbox = async () =>
  ({
    bin_id: "bin-1",
    pending_count: 0,
    pending_asks_count: 0,
    pending_media_count: 0,
    resolved_count: 0,
    moderation_mode: "direct",
    items: [],
  }) as unknown as HouseholdInboxView;

api.getBinWebhooks = async () =>
  ({
    bin_id: "bin-1",
    destinations: [],
    event_catalog: [],
    allow_insights: false,
  }) as unknown as BinWebhooksView;

api.listMyNotifications = async () => ({
  unread_count: 0,
  items: [],
});

createRoot(document.getElementById("root")!).render(<App />);
