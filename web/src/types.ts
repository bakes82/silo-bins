export interface Viewer {
  user_id: number;
  admin: boolean;
  username: string;
  profile_id: string;
  profile_name: string;
  profile_primary: boolean;
  theme: string;
  access_group_id: number;
  parent_access_group_id: number;
}

export type BudgetMode = "oversubscribed" | "strict_seats";

export interface BinSummary {
  id: string;
  template_id?: string;
  name: string;
  description: string;
  access_group_id: number;
  access_group_name?: string;
  max_accounts: number;
  budget_mode: BudgetMode | string;
  group_max_streams: number;
  group_max_transcodes: number;
  stream_priority: number;
  group_eviction_policy: string;
  group_evict_paused_first: boolean;
  allow_sub_bins: boolean;
  allow_shared_collections: boolean;
  allow_home_layout: boolean;
  allow_stop_streams: boolean;
  allow_request_moderation: boolean;
  allow_insights?: boolean;
  dormant_auto_disable_days?: number;
  auto_apply_home_layout: boolean;
  manager_user_ids: number[] | null;
  member_count: number;
  sub_bin_count: number;
  read_only_profile: boolean;
  request_moderation_mode?: RequestModerationMode | string;
  setup_progress?: SetupProgressSummary | null;
}

export interface ScopeStatusItem {
  explicit_granted?: boolean;
  effective_via?: string[];
  scope: string;
  required: boolean;
  granted: boolean;
  summary: string;
  affected_features: string[] | null;
  note?: string;
}

export interface ServerCapabilities {
  time_controls?: boolean;
  checked: boolean;
  checked_at?: string | null;
  source?: string;
  rate_tier?: string;
  scopes?: Record<string, boolean> | null;
  probe_errors?: Record<string, string> | null;
  access_groups_read: boolean;
  users: boolean;
  profiles: boolean;
  collections: boolean;
  home_sections: boolean;
  catalog_read: boolean;
  subgroups: boolean;
  invitations: boolean;
  requests_moderate: boolean;
  monitor_read: boolean;
  sessions_summary: boolean;
  sessions_control: boolean;
  scope_items?: ScopeStatusItem[] | null;
}

export interface BootstrapResponse {
  configured: boolean;
  viewer: Viewer;
  default_mode: "owner" | "manager" | "member" | "unconfigured" | "none";
  managed_bins: BinSummary[] | null;
  member_bin?: BinSummary | null;
  terminology?: ResolvedTerminology;
  server_capabilities?: ServerCapabilities;
}

export interface AccessGroup {
  id: string;
  parent_group_id: string | null;
  name: string;
  description: string;
  library_ids: string[] | null;
  max_playback_quality: string;
  download_allowed: boolean;
  download_transcode_allowed: boolean;
  transcode_allowed: boolean;
  audio_transcode_allowed: boolean;
  max_streams: number;
  max_transcodes: number;
  group_max_streams: number;
  group_max_transcodes: number;
  stream_priority: number;
  group_eviction_policy: string;
  group_evict_paused_first: boolean;
  max_remote_stream_bitrate_kbps: number;
  max_local_stream_bitrate_kbps: number;
  max_profiles: number;
  allowed_permissions: string[] | null;
  requests_allowed: boolean;
  is_default: boolean;
  member_count?: number;
}

export interface EffectivePolicy {
  library_ids: string[] | null;
  max_playback_quality: string;
  max_streams: number;
  max_transcodes: number;
  stream_priority: number;
  max_remote_stream_bitrate_kbps: number;
  max_local_stream_bitrate_kbps: number;
  max_profiles: number;
  transcode_allowed: boolean;
  audio_transcode_allowed: boolean;
  download_allowed: boolean;
  download_transcode_allowed: boolean;
  requests_allowed: boolean;
}

export interface AdminUser {
  id: string;
  username: string;
  email: string;
  role: string;
  enabled: boolean;
  is_owner: boolean;
  access_group_id: string | null;
  library_ids?: string[] | null;
  max_playback_quality: string | null;
  max_streams: number | null;
  max_transcodes: number | null;
  stream_priority: number | null;
  max_profiles: number | null;
  transcode_allowed: boolean | null;
  audio_transcode_allowed: boolean | null;
  download_allowed: boolean | null;
  download_transcode_allowed: boolean | null;
  requests_allowed: boolean | null;
  effective_policy: EffectivePolicy;
  created_at: string;
  last_active_at: string | null;
}

export interface UserProfile {
  id: string;
  name: string;
  has_pin: boolean;
  is_primary: boolean;
  is_child: boolean;
  max_content_rating?: string | null;
  max_advisory_age?: number | null;
}

export interface HomeRowConfig {
  id: string;
  title: string;
  kind: "system" | "bin_collection" | "section" | string;
  section_id?: string;
  bin_collection_id?: string;
  visible: boolean;
  position: number;
}

export type ManagerRole = "manager" | "helper";
export type ViewerBinRole = "admin" | "manager" | "helper";

export type DeviceFilterMode = "any" | "include" | "exclude";
export type DeviceCategory = "mobile_tablet" | "tv_living_room" | "web" | "desktop";

export interface Bin {
  id: string;
  revision?: number;
  template_id?: string;
  name: string;
  description: string;
  access_group_id: number;
  manager_user_ids: number[] | null;
  manager_roles?: Record<string, ManagerRole> | null;
  max_accounts: number;
  budget_mode: BudgetMode | string;
  allow_sub_bins: boolean;
  allow_shared_collections: boolean;
  allow_home_layout: boolean;
  allow_stop_streams: boolean;
  allow_request_moderation: boolean;
  request_moderation_mode?: RequestModerationMode | string;
  allow_insights?: boolean;
  dormant_auto_disable_days?: number;
  auto_apply_home_layout: boolean;
  home_layout: HomeRowConfig[] | null;
  applied_home_users?: Record<string, string> | null;
  invite_code_ids?: string[] | null;
  new_device_alerts_enabled?: boolean;
  alert_on_new_ip?: boolean;
  created_at: string;
  updated_at: string;
}

export interface SkippedCollectionItem {
  item_id: string;
  title: string;
  reason: string;
}

export interface MirrorState {
  user_id: number;
  username: string;
  profile_id: string;
  profile_name: string;
  collection_id: string;
  synced_items: number;
  filtered_items: number;
  skipped_items?: SkippedCollectionItem[] | null;
  content_fingerprint?: string;
  last_synced_at: string;
  last_error?: string;
  last_error_at?: string | null;
}

export interface SharedCollectionSyncSummary {
  total_targets: number;
  synced_mirrors: number;
  skipped_mirrors: number;
  failed_mirrors: number;
  partial_failure: boolean;
  last_error?: string;
  last_synced_at: string;
}

export interface CollectionDeleteResult {
  deleted_mirrors: number;
  failed_mirrors: number;
  pending_cleanup_count: number;
  partial_cleanup_failure: boolean;
  cleanup_errors?: string[] | null;
}

export type HomeProfileScope = "primary" | "all" | "child" | "adult";
export type CollectionTargetProfileMode = "primary" | "all" | "child" | "specific";

export interface BinMemberProfileOption {
  key: string; // "<user_id>:<profile_id>"
  user_id: number;
  username: string;
  group_id: number;
  group_name: string;
  profile_id: string;
  profile_name: string;
  is_primary: boolean;
  is_child: boolean;
  max_content_rating?: string | null;
  max_advisory_age?: number | null;
}

export interface SharedCollection {
  id: string;
  bin_id: string;
  title: string;
  description: string;
  source_collection_id?: string;
  source_username?: string;
  item_ids: string[] | null;
  target_sub_group_ids?: number[] | null;
  target_profile_mode?: CollectionTargetProfileMode;
  target_profile_keys?: string[] | null;
  pin_to_home: boolean;
  mirrors?: Record<string, MirrorState> | null;
  last_sync_summary?: SharedCollectionSyncSummary | null;
  created_at: string;
  updated_at: string;
}

export interface AuditEntry {
  id: string;
  timestamp: string;
  bin_id: string;
  bin_name?: string;
  actor_user_id: number;
  actor_username: string;
  action: string;
  target: string;
  detail: string;
}

export interface BinTemplate {
  id: string;
  name: string;
  description: string;
  max_accounts: number;
  budget_mode: BudgetMode | string;
  allow_sub_bins: boolean;
  allow_shared_collections: boolean;
  allow_home_layout: boolean;
  allow_stop_streams: boolean;
  allow_request_moderation: boolean;
  request_moderation_mode?: RequestModerationMode | string;
  allow_insights?: boolean;
  dormant_auto_disable_days?: number;
  auto_apply_home_layout: boolean;
  recommended_group_max_streams?: number;
  recommended_group_max_transcodes?: number;
  created_at: string;
  updated_at: string;
}

export interface BinTemplateInput {
  name: string;
  description: string;
  max_accounts: number;
  budget_mode: BudgetMode;
  allow_sub_bins: boolean;
  allow_shared_collections: boolean;
  allow_home_layout: boolean;
  allow_stop_streams: boolean;
  allow_request_moderation: boolean;
  request_moderation_mode?: RequestModerationMode | string;
  allow_insights?: boolean;
  dormant_auto_disable_days?: number;
  auto_apply_home_layout: boolean;
  recommended_group_max_streams: number;
  recommended_group_max_transcodes: number;
}

export interface CrossBinDemandBinRef {
  bin_id: string;
  bin_name: string;
  member_count: number;
  pending_count: number;
}

export interface CrossBinDemandItem {
  key: string;
  media_type: string;
  tmdb_id?: number;
  title: string;
  year?: number;
  bin_count: number;
  member_count: number;
  request_count: number;
  pending_count: number;
  pending_request_ids?: string[] | null;
  bins: CrossBinDemandBinRef[] | null;
  latest_at: string;
}

export interface CrossBinDemandApproveResult {
  approved: number;
  failed: number;
  errors?: string[] | null;
}

export interface OwnerOverview {
  bins: BinSummary[] | null;
  bin_templates?: BinTemplate[] | null;
  top_level_groups: AccessGroup[] | null;
  candidate_users: AdminUser[] | null;
  recent_audit: AuditEntry[] | null;
  upgrade_radar?: BinUpgradeRadarRow[] | null;
  demand_radar?: CrossBinDemandItem[] | null;
}

export interface BinInput {
  template_id?: string;
  name: string;
  description: string;
  access_group_id: number;
  manager_user_ids: number[];
  manager_roles?: Record<string, ManagerRole>;
  max_accounts: number;
  budget_mode: BudgetMode;
  allow_sub_bins: boolean;
  allow_shared_collections: boolean;
  allow_home_layout: boolean;
  allow_stop_streams: boolean;
  allow_request_moderation: boolean;
  request_moderation_mode?: RequestModerationMode | string;
  allow_insights?: boolean;
  dormant_auto_disable_days?: number;
  auto_apply_home_layout: boolean;
}

export interface LiveBinSession {
  session_id: string;
  user_id: string;
  username: string;
  profile_name: string;
  media_title: string;
  media_type: string;
  series_title?: string;
  play_method: string;
  effective_play_method: string;
  is_paused: boolean;
  position_seconds: number;
  file_duration: number;
  client_name: string;
  client_ip?: string;
  device_id?: string;
  device_platform?: string;
  device_key?: string;
  device_nickname?: string;
  device_category?: DeviceCategory | string;
  started_at: string;
  controllable: boolean;
  display_title: string;
  sub_group_name: string;
  effective_priority: number;
  remaining_seconds: number;
  is_transcoding: boolean;
  is_next_eviction_victim: boolean;
}

export interface BinMemberView extends AdminUser {
  sub_group_name: string;
  is_sub_group: boolean;
  is_manager: boolean;
  manager_role?: ManagerRole | "";
  expires_at?: string | null;
  expiry_action?: "disable" | "delete" | "";
  member_note?: string;
  inactive_days?: number;
  is_dormant?: boolean;
  is_expired?: boolean;
}

export interface BinOverview {
  bin: Bin;
  viewer_role?: ViewerBinRole;
  parent_group: AccessGroup;
  sub_groups: AccessGroup[] | null;
  members: BinMemberView[] | null;
  active_streams: number;
  active_transcodes: number;
  paused_streams: number;
  allocated_streams: number;
  allocated_transcodes: number;
  full_session_telemetry: boolean;
  live_sessions: LiveBinSession[] | null;
  collections: SharedCollection[] | null;
  pending_requests_count: number;
  pending_asks_count?: number;
  pending_invites_count: number;
  active_passes_count?: number;
  recent_audit: AuditEntry[] | null;
  read_only_profile: boolean;
}

export interface BinLiveStatus {
  bin_id: string;
  bin_revision: number;
  member_count: number;
  allocated_streams: number;
  allocated_transcodes: number;
  active_streams: number;
  active_transcodes: number;
  paused_streams: number;
  full_session_telemetry: boolean;
  live_sessions: LiveBinSession[] | null;
  pending_requests_count: number;
  pending_asks_count: number;
  pending_invites_count: number;
  active_passes_count: number;
  updated_at: string;
}

export interface SubBinInput {
  name: string;
  description: string;
  library_ids?: string[];
  max_playback_quality: string;
  max_streams: number;
  max_transcodes: number;
  group_max_streams: number;
  group_max_transcodes: number;
  stream_priority: number;
  group_eviction_policy: string;
  group_evict_paused_first: boolean;
  max_profiles: number;
  transcode_allowed: boolean;
  audio_transcode_allowed: boolean;
  download_allowed: boolean;
  requests_allowed: boolean;
}

export interface MemberCreateInput {
  username: string;
  email: string;
  password: string;
  require_password_change: boolean;
  default_profile_name: string;
  access_group_id: number;
  max_streams?: number | null;
  max_transcodes?: number | null;
  stream_priority?: number | null;
  max_profiles?: number | null;
  max_playback_quality?: string | null;
  transcode_allowed?: boolean | null;
  download_allowed?: boolean | null;
  requests_allowed?: boolean | null;
  expires_at?: string | null;
  expiry_action?: "disable" | "delete";
  member_note?: string;
}

export interface MemberUpdateInput {
  access_group_id?: number | null;
  enabled?: boolean | null;
  max_streams?: number | null;
  max_transcodes?: number | null;
  stream_priority?: number | null;
  max_profiles?: number | null;
  max_playback_quality?: string | null;
  transcode_allowed?: boolean | null;
  download_allowed?: boolean | null;
  requests_allowed?: boolean | null;
  password?: string;
  expires_at?: string | null;
  expiry_action?: "disable" | "delete";
  member_note?: string;
}

export interface ProfileCreateInput {
  name: string;
  pin?: string;
  is_child: boolean;
  max_content_rating?: string;
  max_advisory_age?: number;
}

export interface ProfileUpdateInput {
  name?: string;
  pin?: string;
  clear_pin?: boolean;
  is_child?: boolean;
  max_content_rating?: string;
  max_advisory_age?: number;
}

export interface CatalogItem {
  content_id: string;
  title: string;
  type: string;
  year?: number;
  poster_url?: string;
  content_rating?: string;
}

export interface SharedCollectionInput {
  title: string;
  description: string;
  item_ids: string[];
  target_sub_group_ids?: number[];
  pin_to_home: boolean;
}

export interface SourceCollectionItem {
  source_user_id: number;
  source_username: string;
  source_profile_id: string;
  source_collection_id: string;
  name: string;
  description: string;
  collection_type: string;
  item_count: number;
  shared: boolean;
  bin_collection_id?: string;
  target_sub_group_ids: number[] | null;
  target_profile_mode?: CollectionTargetProfileMode;
  target_profile_keys?: string[] | null;
  pin_to_home: boolean;
  mirrors?: Record<string, MirrorState> | null;
  last_sync_summary?: SharedCollectionSyncSummary | null;
  cleanup_result?: CollectionDeleteResult | null;
}

export interface SourceCollectionShareInput {
  source_user_id: number;
  source_profile_id: string;
  source_collection_id: string;
  enabled: boolean;
  target_sub_group_ids: number[];
  target_profile_mode?: CollectionTargetProfileMode;
  target_profile_keys?: string[] | null;
  pin_to_home?: boolean;
  cleanup_mirrors?: boolean;
}

export interface ProfileSectionSetting {
  id: string;
  title: string;
  default_title: string;
  section_type: string;
  position: number;
  hidden: boolean;
  is_custom: boolean;
  visible_to_profile: boolean;
}

export type HomeApplyMode = "once" | "always";

export interface ScopedHomeLayoutView {
  id: string;
  scope_kind: "sub_group" | "user" | "profile";
  target_group_id?: number;
  target_user_id?: number;
  target_profile_id?: string;
  target_label: string;
  profile_scope?: HomeProfileScope;
  rows: HomeRowConfig[] | null;
  apply_mode: HomeApplyMode;
  auto_apply_new_member: boolean;
  applied_count: number;
  target_member_count: number;
  updated_at: string;
}

export interface ScopedHomeLayoutUpsertInput {
  scope_kind: "sub_group" | "user" | "profile";
  target_group_id?: number;
  target_user_id?: number;
  target_profile_id?: string;
  profile_scope?: HomeProfileScope;
  rows: HomeRowConfig[];
  apply_mode: HomeApplyMode;
  auto_apply_new_member: boolean;
}

export interface HomeLayoutView {
  rows: HomeRowConfig[] | null;
  auto_apply: boolean;
  apply_mode?: HomeApplyMode;
  profile_scope?: HomeProfileScope;
  applied_count: number;
  total_members: number;
  scoped_layouts?: ScopedHomeLayoutView[] | null;
  server_sections: ProfileSectionSetting[] | null;
  bin_collections: SharedCollection[] | null;
  schedules?: ScheduledHomeLayout[] | null;
  active_schedule_id?: string;
}

export interface HomeLayoutSaveInput {
  rows: HomeRowConfig[];
  auto_apply: boolean;
  apply_mode?: HomeApplyMode;
  profile_scope?: HomeProfileScope;
}

export interface HomeLayoutPushResult {
  applied: number;
  failed: number;
  errors?: string[];
}

export interface Invitation {
  id: string;
  email: string;
  delivery: string;
  role: string;
  access_group_id: string | null;
  status: string;
  note: string;
  expires_at: string;
}

export interface InvitationDelivery {
  invitation: Invitation;
  claim_url: string;
  delivery_status: string;
}

export interface InviteCode {
  id: string;
  code: string;
  label: string;
  note?: string;
  access_group_id?: string | null;
  max_uses: number;
  use_count: number;
  enabled: boolean;
}

export interface BinRequestView {
  id: string;
  requested_by_user_id: string;
  requested_by_profile_id: string;
  title: string;
  media_type: string;
  year?: number | null;
  status: string;
  outcome: string;
  state: string;
  outcome_reason?: string;
  created_at: string;
  requester_username: string;
  progress?: RequestProgressInfo | null;
  follower_count?: number;
}

export interface BinInvitesView {
  invitations: Invitation[] | null;
  invite_codes: InviteCode[] | null;
  requests: BinRequestView[] | null;
  invite_meta?: Record<string, BinInviteMeta> | null;
}

export interface BinInviteCreateInput {
  email: string;
  delivery: "link" | "email";
  access_group_id: number;
  note: string;
  intended_role?: "" | "member" | "helper";
}

export interface BinInviteCodeCreateInput {
  code: string;
  label: string;
  note?: string;
  access_group_id?: number;
  max_uses: number;
}

export interface BinInviteCodeUpdateInput {
  label?: string;
  note?: string;
  access_group_id?: number;
  max_uses?: number;
  enabled?: boolean;
}

export interface MemberHubCollection {
  id: string;
  title: string;
  description: string;
  synced_items: number;
  total_items: number;
}

export interface MemberTimeStatus {
  rule_id?: string;
  rule_name: string;
  scope_kind: TimeRuleScopeKind | string;
  enforcement_mode?: "stop_all" | "transcode_only";
  device_filter_mode?: DeviceFilterMode;
  device_categories?: DeviceCategory[] | null;
  device_patterns?: string[] | null;
  used_today_minutes: number;
  effective_today_limit_minutes: number;
  remaining_today_minutes?: number | null;
  used_week_minutes: number;
  weekly_limit_minutes: number;
  remaining_week_minutes?: number | null;
  in_allowed_window: boolean;
  next_window_change: string;
  is_frozen: boolean;
  freeze_reason?: string;
  status: TimeRuleHealthStatus | string;
  history_degraded?: boolean;
  history_error?: string;
}

export interface NewArrivalItem {
  content_id: string;
  title: string;
  display_title: string;
  series_title?: string;
  season_number?: number;
  episode_number?: number;
  type: string;
  year?: number;
  content_rating?: string;
  poster_url?: string;
  added_at: string;
}

export type MemberAskKind = "extra_time" | "title_pass" | "reward_request";
export type MemberAskStatus = "pending" | "approved" | "declined";

export interface MemberAsk {
  id: string;
  bin_id: string;
  user_id: number;
  username: string;
  profile_id?: string;
  profile_name?: string;
  is_primary_profile?: boolean;
  kind: MemberAskKind;
  status: MemberAskStatus;
  requested_minutes?: number;
  target_rule_id?: string;
  target_rule_name?: string;
  media_item_id?: string;
  media_title?: string;
  media_type?: string;
  media_year?: number;
  content_rating?: string;
  duration_hours?: number;
  reward_preset_label?: string;
  requested_note?: string;
  approved_minutes?: number;
  credited_minutes?: number;
  note?: string;
  caveat?: string;
  manager_note?: string;
  created_at: string;
  resolved_at?: string | null;
  resolved_by_user_id?: number;
  resolved_by_username?: string;
  granted_pass_id?: string;
}

export interface MemberAskCreateInput {
  kind: MemberAskKind;
  requested_minutes?: number;
  target_rule_id?: string;
  media_item_id?: string;
  media_title?: string;
  media_type?: string;
  media_year?: number;
  content_rating?: string;
  duration_hours?: number;
  reward_preset_label?: string;
  requested_note?: string;
  note?: string;
}

export interface MemberAskResolveInput {
  manager_note?: string;
  override_minutes?: number;
  reward_minutes?: number;
  override_duration_hours?: number;
}

export interface ScreenTimeBankConfig {
  enabled: boolean;
  rollover_enabled: boolean;
  max_rollover_per_day_minutes: number;
  max_bank_balance_minutes: number;
  redeem_step_minutes: number;
  reward_note_presets?: string[];
}

export type ScreenTimeBankTxKind = "deposit" | "deduct" | "rollover" | "redeem";

export interface ScreenTimeBankTx {
  id: string;
  timestamp: string;
  kind: ScreenTimeBankTxKind;
  minutes: number;
  balance_after: number;
  note?: string;
  actor_user_id?: number;
  actor_username?: string;
  target_rule_id?: string;
  target_rule_name?: string;
}

export interface MemberScreenTimeBankView {
  user_id: number;
  username: string;
  sub_group_name?: string;
  balance_minutes: number;
  last_rollover_date?: string;
  transactions: ScreenTimeBankTx[] | null;
  eligible_rule_ids?: string[] | null;
}

export interface BinTimeBankView {
  config: ScreenTimeBankConfig;
  members: MemberScreenTimeBankView[] | null;
}

export interface TimeBankAdjustInput {
  user_id: number;
  minutes: number;
  note?: string;
}

export interface TimeBankRedeemInput {
  minutes: number;
  rule_id?: string;
}

export interface MemberHubTimeBankView {
  enabled: boolean;
  rollover_enabled: boolean;
  max_rollover_per_day_minutes: number;
  max_bank_balance_minutes: number;
  redeem_step_minutes: number;
  balance_minutes: number;
  reward_note_presets?: string[] | null;
  transactions: ScreenTimeBankTx[] | null;
  eligible_rules: { id: string; name: string }[] | null;
  last_granted_minutes?: number;
  last_charged_minutes?: number;
  caveat?: string;
}

export interface BinDeviceRecord {
  key: string;
  user_id: number;
  username: string;
  device_id?: string;
  raw_name: string;
  client_name?: string;
  platform?: string;
  category: DeviceCategory | string;
  nickname?: string;
  trusted: boolean;
  known_ips?: string[] | null;
  last_ip?: string;
  last_location?: string;
  first_seen_at: string;
  last_seen_at: string;
}

export interface BinDevicesView {
  items: BinDeviceRecord[] | null;
  new_device_alerts_enabled: boolean;
  alert_on_new_ip: boolean;
}

export interface BinDeviceUpdateInput {
  nickname?: string;
  trusted?: boolean;
}

export interface BinDeviceAlertSettingsInput {
  new_device_alerts_enabled: boolean;
  alert_on_new_ip: boolean;
}

export interface MemberHubView {
  bin: BinSummary;
  manager_names: string[] | null;
  helper_names?: string[] | null;
  member: AdminUser;
  sub_group_name: string;
  pool_active_streams: number;
  pool_max_streams: number;
  pool_active_transcodes: number;
  pool_max_transcodes: number;
  collections: MemberHubCollection[] | null;
  new_this_week?: NewArrivalItem[] | null;
  home_layout_available: boolean;
  home_layout_applied_at?: string;
  home_layout_source?: string;
  home_layout_apply_mode?: HomeApplyMode;
  time_statuses?: MemberTimeStatus[] | null;
  effective_policy?: EffectivePolicyStatus | null;
  time_bank?: MemberHubTimeBankView | null;
  my_asks?: MemberAsk[] | null;
  latest_receipt?: DecisionReceipt | null;
  my_receipts?: DecisionReceipt[] | null;
  active_passes?: TimedPassView[] | null;
  transcode_tip?: TranscodeCoachTip | null;
  rewind?: MemberRewind | null;
  onboarding?: MemberOnboardingView | null;
}

export type TimeRuleScopeKind = "bin" | "sub_group" | "user" | "profile";

export type TimeRuleHealthStatus =
  | "ok"
  | "warning"
  | "blocked_schedule"
  | "blocked_quota"
  | "frozen";

export interface ScheduleWindow {
  days: number[]; // 0=Sun .. 6=Sat
  start_time: string; // "07:00"
  end_time: string; // "20:30"
}

export interface TimeRuleInput {
  name: string;
  enabled: boolean;
  timezone: string;
  scope_kind: TimeRuleScopeKind;
  enforcement_mode?: "stop_all" | "transcode_only";
  device_filter_mode?: DeviceFilterMode;
  device_categories?: DeviceCategory[];
  device_patterns?: string[];
  target_group_id?: number;
  target_user_id?: number;
  target_profile_id?: string;
  target_label?: string;
  allowed_windows: ScheduleWindow[];
  daily_limit_minutes: number;
  weekend_limit_minutes: number;
  weekly_limit_minutes: number;
  warn_milestones_minutes: number[];
  finish_episode_grace_minutes: number;
}

export interface TimeAdjustmentEntry {
  id: string;
  timestamp: string;
  date: string;
  minutes: number;
  result_bonus: number;
  reset?: boolean;
  note?: string;
  actor_user_id: number;
  actor_username: string;
}

export interface TimeRuleMemberUsage {
  user_id: number;
  username: string;
  minutes_today: number;
  minutes_week: number;
  plays_today: number;
  plays_week: number;
}

export interface TimeRuleWatchLogEntry {
  session_id: string;
  user_id: number;
  username: string;
  profile_name: string;
  title: string;
  media_type: string;
  play_method: string;
  client_name: string;
  device_nickname?: string;
  device_category?: DeviceCategory | string;
  started_at: string;
  ended_at?: string;
  watched_minutes: number;
  is_today: boolean;
  is_live: boolean;
  cumulative_today_minutes?: number;
  went_over_limit?: boolean;
  crossed_limit?: boolean;
  over_limit_by_minutes?: number;
}

export interface TimeRuleStatus {
  enforcement_suspended?: boolean;
  missing_permissions?: string[];
  id: string;
  bin_id: string;
  name: string;
  managed_by_routine_id?: string;
  managed_routine_version?: number;
  enabled: boolean;
  timezone: string;
  scope_kind: TimeRuleScopeKind;
  enforcement_mode?: "stop_all" | "transcode_only";
  device_filter_mode?: DeviceFilterMode;
  device_categories?: DeviceCategory[] | null;
  device_patterns?: string[] | null;
  target_group_id?: number;
  target_user_id?: number;
  target_profile_id?: string;
  target_label?: string;
  allowed_windows: ScheduleWindow[];
  daily_limit_minutes: number;
  weekend_limit_minutes: number;
  weekly_limit_minutes: number;
  warn_milestones_minutes: number[];
  finish_episode_grace_minutes: number;
  frozen_until?: string | null;
  freeze_reason?: string;
  bonus_date?: string;
  bonus_minutes?: number;
  adjustments?: TimeAdjustmentEntry[] | null;
  // Live computed fields:
  used_today_minutes: number;
  base_today_limit_minutes?: number;
  effective_today_limit_minutes: number;
  remaining_today_minutes?: number | null;
  used_week_minutes: number;
  remaining_week_minutes?: number | null;
  in_allowed_window: boolean;
  next_window_change: string;
  is_frozen: boolean;
  status: TimeRuleHealthStatus;
  history_degraded?: boolean;
  history_error?: string;
  member_usage_today?: TimeRuleMemberUsage[] | null;
  today_adjustments?: TimeAdjustmentEntry[] | null;
}

export interface TimeRuleLogView {
  rule: TimeRuleStatus;
  local_date: string;
  over_limit_sessions_count?: number;
  member_breakdown: TimeRuleMemberUsage[] | null;
  watch_log: TimeRuleWatchLogEntry[] | null;
  adjustments: TimeAdjustmentEntry[] | null;
}

export interface BinTimeControlsSummary {
  enforcement_suspended?: boolean;
  missing_permissions?: string[];
  active_rules: number;
  frozen_count: number;
  enforcement_interval_seconds: number;
  last_enforced_at?: string;
  warnings_sent_today: number;
  stops_today: number;
  history_degraded?: boolean;
  history_error?: string;
}

export interface BinTimeControlsView {
  rules: TimeRuleStatus[];
  summary: BinTimeControlsSummary;
}

export interface TimeControlsEnforceResult {
  checked_sessions: number;
  warnings_sent: number;
  sessions_stopped: number;
}

// --- Activity & Watch-Time Insights ---

export type InsightsRange = "today" | "7d" | "30d" | "90d";

export interface BinInsightsSummary {
  total_watch_minutes: number;
  total_sessions: number;
  completed_sessions: number;
  active_viewers: number;
  direct_play_sessions: number;
  remux_sessions: number;
  transcode_sessions: number;
  direct_play_percent: number;
  peak_concurrent_streams: number;
}

export interface MemberInsightRow {
  user_id: number;
  username: string;
  sub_group_name: string;
  watch_minutes: number;
  sessions: number;
  completed_sessions: number;
  direct_sessions: number;
  transcode_sessions: number;
  transcode_percent: number;
  last_watched_at?: string;
  last_title?: string;
}

export interface TitleInsightRow {
  media_item_id: string;
  title: string;
  media_type: string;
  plays: number;
  watch_minutes: number;
  unique_viewers: number;
}

export interface HourlyInsightBucket {
  hour: number;
  sessions: number;
  watch_minutes: number;
}

export interface ClientInsightRow {
  client_name: string;
  sessions: number;
  transcode_sessions: number;
}

export interface BinInsightsView {
  range: InsightsRange | string;
  generated_at: string;
  incomplete?: boolean;
  incomplete_reason?: string;
  summary: BinInsightsSummary;
  members: MemberInsightRow[] | null;
  top_titles: TitleInsightRow[] | null;
  hourly_activity: HourlyInsightBucket[] | null;
  clients: ClientInsightRow[] | null;
  transcode_coach?: TranscodeCoachTip[] | null;
  sharing_alerts?: SharingAlert[] | null;
  drop_off_analytics?: DropOffAnalytics;
  bandwidth?: BandwidthBreakdown;
  killed_streams?: KilledStreamEntry[] | null;
  rewind?: BinRewindSummary;
  records?: BinInsightRecords;
}

// --- Lifecycle & Broadcast ---

export interface BinLifecyclePolicyInput {
  dormant_auto_disable_days: number;
  sweep_now?: boolean;
}

export interface BinLifecyclePolicyResult {
  dormant_auto_disable_days: number;
  swept_expired: number;
  swept_dormant: number;
}

export interface LifecycleSweepResult {
  bins_checked: number;
  dormant_auto_disable_days?: number;
  swept_expired: number;
  swept_dormant: number;
  expired_disabled: number;
  expired_deleted: number;
  dormant_disabled: number;
  affected_users: string[] | null;
}

export interface MemberLifecycleInput {
  expires_at?: string | null;
  clear_expiry?: boolean;
  extend_days?: number;
  expiry_action?: "disable" | "delete";
  note?: string;
}

export interface BinBroadcastInput {
  message: string;
  target_group_id?: number;
}

export interface BinBroadcastResult {
  sent: number;
  skipped: number;
  recipients: string[] | null;
}

export interface MemberLoginSession {
  id: string;
  device_name: string;
  device_platform?: string;
  ip_address: string;
  created_at: string;
  expires_at: string;
  last_seen_at?: string | null;
  current: boolean;
}

export interface MemberLoginSessionsView {
  user_id: number;
  username: string;
  active_streams: number;
  sessions: MemberLoginSession[];
}

export interface MemberSignOutResult {
  login_sessions_revoked: number;
  streams_stopped: number;
}

// --- Bin Libraries & Generic Timed Passes ---

export interface BinLibrary {
  id: string;
  name: string;
  type: string;
}

export interface TimedPassOverrideSpec {
  add_library_ids?: string[];
  add_library_names?: string[];
  transcode_allowed?: boolean | null;
  download_allowed?: boolean | null;
  requests_allowed?: boolean | null;
  max_streams?: number | null;
  max_transcodes?: number | null;
  stream_priority?: number | null;
  max_playback_quality?: string | null;
  access_group_id?: number | null;
  access_group_name?: string;
}

export type TimedPassEffectiveState =
  | "applying"
  | "active"
  | "expired"
  | "revoked"
  | "revert_failed"
  | "detached"
  | "failed";

export interface TimedPassView {
  id: string;
  operation_id?: string;
  bin_id: string;
  detached?: boolean;
  detached_reason?: string;
  user_id: number;
  username: string;
  profile_id?: string;
  profile_name?: string;
  kind: "title_unlock" | "policy_boost";
  label: string;
  summary: string;
  reason?: string;
  status: "applying" | "active" | "expired" | "revoked" | "failed" | string;
  title_id?: string;
  title_name?: string;
  title_rating?: string;
  pre_existing_allowed?: boolean;
  overrides?: TimedPassOverrideSpec;
  superseded_fields?: string[] | null;
  revert_conflicts?: string[] | null;
  created_by_user_id: number;
  created_by_name: string;
  created_at: string;
  expires_at: string;
  reverted_at?: string | null;
  revert_error?: string;
  remaining_seconds: number;
  is_active: boolean;
  effective_state?: TimedPassEffectiveState | string;
  state_label?: string;
  actor_username?: string;
  target_display_name?: string;
  target_scope_kind?: "profile" | "account" | string;
  target_scope_label?: string;
  can_retry_revert?: boolean;
  has_superseded_edits?: boolean;
  superseded_summary?: string;
}

export interface TimedPassPreview {
  kind: "title_unlock" | "policy_boost" | string;
  target_user_id: number;
  target_username: string;
  target_profile_id?: string;
  target_profile_name?: string;
  target_display_name: string;
  target_scope_kind: "profile" | "account" | string;
  target_scope_label: string;
  expires_at: string;
  expires_at_label: string;
  timezone: string;
  summary_line: string;
  before_summary: string;
  after_summary: string;
  distinction_note: string;
  warnings?: string[] | null;
  will_clamp_to_ceiling?: boolean;
  already_permitted?: boolean;
}

export interface TimedPassCreateInput {
  user_id: number;
  profile_id?: string;
  kind: "title_unlock" | "policy_boost";
  label?: string;
  reason?: string;
  duration_hours?: number;
  expires_at?: string;
  title_id?: string;
  title_name?: string;
  title_rating?: string;
  overrides?: TimedPassOverrideSpec;
}

// --- Instant QR Guest Pass ---

export interface GuestPassCreateInput {
  label: string;
  username?: string;
  access_group_id: number;
  duration_hours: number;
  expiry_action: "delete" | "disable";
  max_streams?: number | null;
  transcode_allowed?: boolean | null;
  note?: string;
}

export interface GuestPassResult {
  member: BinMemberView;
  username: string;
  password: string;
  expires_at: string;
  expiry_action: "delete" | "disable";
  sub_group_name: string;
  label: string;
}

// --- Transcode Coach & Sharing Alerts ---

export interface TranscodeCoachTip {
  user_id: number;
  username: string;
  sub_group_name: string;
  client_name: string;
  transcode_sessions: number;
  total_sessions: number;
  transcode_percent: number;
  primary_reason: string;
  reason_label: string;
  recommendation: string;
  sample_title?: string;
}

export interface SharingAlert {
  user_id: number;
  username: string;
  sub_group_name: string;
  kind: "simultaneous_multi_ip" | "ip_sprawl" | "device_sprawl";
  severity: "high" | "medium";
  title: string;
  detail: string;
  distinct_ips: number;
  distinct_devices: number;
  sample_ips: string[] | null;
  sample_devices: string[] | null;
  detected_at: string;
}

// --- Owner Upgrade Radar ---

export interface BinUpgradeRadarRow {
  bin_id: string;
  bin_name: string;
  access_group_name: string;
  member_count: number;
  max_accounts: number;
  group_max_streams: number;
  group_max_transcodes: number;
  active_streams: number;
  active_transcodes: number;
  peak_streams_7d: number;
  peak_transcodes_7d: number;
  stream_saturation_hits_7d: number;
  transcode_saturation_hits_7d: number;
  peak_stream_pct: number;
  peak_transcode_pct: number;
  seat_utilization_pct: number;
  status: "hot" | "warm" | "healthy";
  recommendation: string;
  last_saturated_at?: string | null;
}

// --- Per-Bin Multi-Destination Webhooks & Weekly Digest ---

export type WebhookDestinationType = "discord" | "generic";
export type WebhookFormat = WebhookDestinationType | "auto";

export interface WebhookEventDescriptor {
  id: string;
  group:
    | "requests"
    | "time_controls"
    | "pool_insights"
    | "members_passes"
    | "home_collections"
    | string;
  group_label: string;
  label: string;
  description: string;
  requires_insights?: boolean;
}

export interface WebhookDestinationView {
  id: string;
  name: string;
  type: WebhookDestinationType;
  url_host: string;
  has_url: boolean;
  has_signing_secret: boolean;
  enabled: boolean;
  events: string[];
  weekly_digest_enabled: boolean;
  weekly_digest_day: number;
  weekly_digest_hour: number;
  weekly_digest_timezone: string;
  consecutive_failures: number;
  last_sent_at?: string | null;
  last_status?: string;
  last_error?: string;
  last_digest_sent_at?: string | null;
  created_at: string;
  updated_at: string;
}

export interface WebhookDestinationInput {
  name: string;
  type: WebhookDestinationType | "auto";
  url: string; // required on create; blank on edit preserves stored URL
  enabled: boolean;
  events: string[];
  generate_signing_secret?: boolean;
  weekly_digest_enabled: boolean;
  weekly_digest_day: number;
  weekly_digest_hour: number;
  weekly_digest_timezone: string;
}

export interface WebhookDestinationMutationResult {
  destination: WebhookDestinationView;
  signing_secret?: string;
}

export interface BinWebhookConfig {
  enabled: boolean;
  url: string;
  format: WebhookFormat;
  notify_pool_full: boolean;
  notify_new_request: boolean;
  notify_pass_expired: boolean;
  notify_guest_expired: boolean;
  notify_sharing_alert: boolean;
  weekly_digest_enabled: boolean;
  digest_day: number;
  digest_hour: number;
  digest_timezone: string;
  last_sent_at?: string | null;
  last_status?: string;
  last_digest_sent_at?: string | null;
}

export interface WeeklyDigestPreview {
  bin_name: string;
  range_label: string;
  total_watch_minutes: number;
  total_sessions: number;
  active_viewers: number;
  direct_play_percent: number;
  peak_concurrent: number;
  top_viewer_name?: string;
  top_viewer_minutes?: number;
  top_binge_summary?: string;
  top_titles: string[] | null;
  active_passes_count: number;
  transcode_tips_count: number;
  sharing_alerts_count: number;
  killed_streams_count?: number;
  summary_text: string;
}

export type BinWeeklyDigest = WeeklyDigestPreview;

export interface BinWebhooksView {
  destinations: WebhookDestinationView[];
  event_catalog: WebhookEventDescriptor[];
  allow_insights: boolean;
  weekly_digest_preview?: WeeklyDigestPreview | null;
  // Legacy optional fields kept for safety
  config?: BinWebhookConfig;
  detected_format?: string;
  digest_preview?: WeeklyDigestPreview | null;
}

export type BinWebhookView = BinWebhooksView;

export interface WebhookTestResult {
  ok: boolean;
  status?: string;
  http_status?: number;
  duration_ms?: number;
  format_used?: string;
  type?: WebhookDestinationType | string;
  message?: string;
  error?: string;
  destination?: WebhookDestinationView;
}

export interface WeeklyDigestSendResult {
  ok: boolean;
  status?: string;
  http_status?: number;
  duration_ms?: number;
  format_used?: string;
  type?: WebhookDestinationType | string;
  message?: string;
  error?: string;
  destination?: WebhookDestinationView;
  digest?: WeeklyDigestPreview | null;
}

export type WebhookSendResult = WeeklyDigestSendResult;

// --- Deep Insights: Drop-Off, Buffering & Rewatch (#1) ---

export interface DropOffTitleRow {
  media_item_id: string;
  title: string;
  media_type: string;
  early_stops: number;
  total_plays: number;
  avg_completion_pct: number;
  avg_paused_minutes: number;
  buffering_plays: number;
  sample_clients: string[] | null;
}

export interface RewatchTitleRow {
  media_item_id: string;
  title: string;
  media_type: string;
  total_plays: number;
  unique_viewers: number;
  top_rewatcher: string;
  top_rewatcher_plays: number;
  total_watch_minutes: number;
}

export interface BufferingFrictionRow {
  user_id: number;
  username: string;
  client_name: string;
  buffering_sessions: number;
  heavy_pause_sessions: number;
  total_paused_minutes: number;
  sample_title: string;
}

export interface DropOffAnalytics {
  early_drop_off_count: number;
  early_drop_off_rate: number;
  buffering_events_count: number;
  total_paused_minutes: number;
  early_drop_offs: DropOffTitleRow[] | null;
  top_rewatched: RewatchTitleRow[] | null;
  buffering_hotspots: BufferingFrictionRow[] | null;
}

// --- Deep Insights: Local vs. Remote & Upload Bandwidth (#2) ---

export interface MemberBandwidthRow {
  user_id: number;
  username: string;
  sub_group_name: string;
  local_sessions: number;
  remote_sessions: number;
  local_gb: number;
  remote_gb: number;
  total_gb: number;
  avg_remote_mbps: number;
}

export interface BandwidthBreakdown {
  local_sessions: number;
  remote_sessions: number;
  unknown_location_sessions: number;
  remote_percent: number;
  estimated_local_gb: number;
  estimated_remote_gb: number;
  estimated_total_gb: number;
  peak_remote_mbps: number;
  members: MemberBandwidthRow[] | null;
}

// --- Killed / Terminated Streams Log ---

export type KilledStreamSource =
  | "manual_stop"
  | "time_freeze"
  | "time_schedule"
  | "time_quota"
  | "sign_out_all"
  | "core_terminated";

export interface KilledStreamEntry {
  id: string;
  timestamp: string;
  session_id?: string;
  user_id?: number;
  username: string;
  profile_name?: string;
  title?: string;
  client_name?: string;
  source: KilledStreamSource | string;
  reason: string;
  actor_username: string;
  watched_minutes: number;
}

// --- Bin Rewind & Personal Rewind (#4) ---

export interface BinRewindSuperlative {
  badge: string;
  username: string;
  value_label: string;
  detail: string;
}

export interface BinRewindSummary {
  range_label: string;
  total_hours: number;
  total_plays: number;
  completed_titles: number;
  direct_play_percent: number;
  busiest_day_of_week: string;
  busiest_hour_label: string;
  longest_bin_streak_days: number;
  top_title: string;
  top_title_plays: number;
  superlatives: BinRewindSuperlative[] | null;
}

export interface MemberRewind {
  range_label: string;
  persona: string;
  persona_detail: string;
  total_hours: number;
  total_plays: number;
  completed_count: number;
  direct_play_percent: number;
  longest_streak_days: number;
  favorite_day: string;
  favorite_hour_label: string;
  top_title: string;
  top_title_plays: number;
  favorite_client: string;
}

// --- Deep Insights: Bin Records & Leaderboards ---

export interface BingeSessionRecord {
  user_id?: number;
  username: string;
  series_title: string;
  episodes_in_a_row: number;
  total_watch_minutes: number;
  started_at: string;
  ended_at?: string;
  episode_titles?: string[] | null;
}

export interface PopularMediaRecord {
  media_item_id?: string;
  title: string;
  series_title?: string;
  media_type?: string;
  plays: number;
  unique_viewers: number;
  watch_minutes: number;
}

export interface MemberRecordHighlight {
  user_id?: number;
  username: string;
  sub_group_name?: string;
  streams: number;
  watch_minutes: number;
  direct_play_percent?: number;
}

export interface MarathonDayRecord {
  user_id?: number;
  username: string;
  date: string;
  watch_minutes: number;
  plays: number;
}

export interface PeakConcurrencyRecord {
  concurrent_streams: number;
  at?: string;
  active_usernames?: string[] | null;
}

export interface BinInsightRecords {
  longest_binges?: BingeSessionRecord[] | null;
  most_popular_series?: PopularMediaRecord[] | null;
  most_popular_movies?: PopularMediaRecord[] | null;
  most_popular_episodes?: PopularMediaRecord[] | null;
  most_streams_member?: MemberRecordHighlight | null;
  most_watch_time_member?: MemberRecordHighlight | null;
  longest_single_day?: MarathonDayRecord | null;
  peak_concurrency?: PeakConcurrencyRecord | null;
  most_popular_platform?: string;
  most_popular_platform_plays?: number;
  avg_session_minutes?: number;
  avg_daily_streams?: number;
  late_night_sessions?: number;
}

// --- Full Member Activity Log ---

export interface BinActivityQuery {
  range?: InsightsRange;
  user_id?: number;
  profile_name?: string;
  method?: "" | "direct" | "remux" | "transcode";
  location?: "" | "local" | "remote";
  outcome?: "" | "completed" | "dropped" | "terminated";
  q?: string;
  limit?: number;
}

export type BinActivityParams = BinActivityQuery;

export interface BinActivityEntry {
  session_id: string;
  user_id: number;
  username: string;
  profile_name: string;
  sub_group_name: string;
  media_item_id: string;
  title: string;
  media_type: string;
  library_name?: string;
  started_at: string;
  ended_at?: string;
  watched_minutes: number;
  duration_minutes: number;
  completion_percent: number;
  paused_minutes: number;
  completed: boolean;
  is_live: boolean;
  play_method: string;
  end_reason?: string;
  kill_reason?: string;
  adaptation_reasons: string[] | null;
  client_name: string;
  device_platform?: string;
  device_nickname?: string;
  device_category?: DeviceCategory | string;
  client_ip?: string;
  stream_location?: string;
  source_video_codec?: string;
  source_resolution?: string;
  target_resolution?: string;
  estimated_mb: number;
}

export interface BinActivityView {
  range: InsightsRange | string;
  total_matched: number;
  items: BinActivityEntry[] | null;
  incomplete?: boolean;
  incomplete_reason?: string;
}

// --- Interactive Onboarding Wizard (#7) ---

export interface OnboardingLink {
  label: string;
  url: string;
  platform?: string;
}

export interface BinOnboardingConfig {
  enabled: boolean;
  headline: string;
  welcome_message: string;
  house_rules: string[] | null;
  show_direct_play_tips: boolean;
  show_apply_home_step: boolean;
  custom_app_links?: OnboardingLink[] | null;
  updated_at?: string | null;
  sub_bin_overrides?: Record<string, BinOnboardingConfig> | null;
}

export interface MemberOnboardingView {
  config: BinOnboardingConfig;
  source_label?: string;
  completed: boolean;
  completed_at?: string;
  home_layout_applied: boolean;
}

// --- Scheduled Home Screens (#8) ---

export interface ScheduledHomeLayout {
  id: string;
  name: string;
  enabled: boolean;
  start_date: string;
  end_date: string;
  timezone: string;
  rows: HomeRowConfig[] | null;
  auto_push: boolean;
  last_activated_at?: string | null;
  last_restored_at?: string | null;
  created_at?: string;
  updated_at?: string;
}

export interface ScheduledHomeLayoutInput {
  name: string;
  enabled: boolean;
  start_date: string;
  end_date: string;
  timezone: string;
  rows: HomeRowConfig[];
  auto_push: boolean;
}

// --- Smart Request Auto-Moderation Rules (#9) ---

export type RequestAutoRuleAction = "approve" | "decline";
export type RequestAutoRuleScope = "bin" | "sub_group" | "user" | "profile";
export type RequestAutoRuleMediaType = "any" | "movie" | "series";
export type RequestAutoRuleAnimeFilter = "any" | "only_anime" | "exclude_anime";

export interface RequestAutoRule {
  id: string;
  name: string;
  enabled: boolean;
  priority?: number;
  action: RequestAutoRuleAction;
  scope_kind: RequestAutoRuleScope;
  target_group_id?: number;
  target_user_id?: number;
  target_user_ids?: number[] | null;
  target_profile_keys?: string[] | null;
  target_label?: string;
  media_type: RequestAutoRuleMediaType;
  max_per_week: number;
  decline_reason?: string;
  min_year?: number;
  max_year?: number;
  min_rating?: number;
  max_rating?: number;
  min_vote_count?: number;
  min_runtime_minutes?: number;
  max_runtime_minutes?: number;
  min_seasons?: number;
  max_seasons?: number;
  anime_filter?: RequestAutoRuleAnimeFilter;
  include_genres?: string[] | null;
  exclude_genres?: string[] | null;
  include_certifications?: string[] | null;
  exclude_certifications?: string[] | null;
  include_actors?: string[] | null;
  include_directors?: string[] | null;
  include_studios?: string[] | null;
  include_keywords?: string[] | null;
  exclude_keywords?: string[] | null;
  release_statuses?: string[] | null;
  match_count: number;
  last_matched_at?: string | null;
  created_at?: string;
  updated_at?: string;
}

export interface RequestAutoRuleInput {
  name: string;
  enabled: boolean;
  priority?: number;
  action: RequestAutoRuleAction;
  scope_kind: RequestAutoRuleScope;
  target_group_id?: number;
  target_user_id?: number;
  target_user_ids?: number[];
  target_profile_keys?: string[] | null;
  media_type: RequestAutoRuleMediaType;
  max_per_week: number;
  decline_reason?: string;
  min_year?: number;
  max_year?: number;
  min_rating?: number;
  max_rating?: number;
  min_vote_count?: number;
  min_runtime_minutes?: number;
  max_runtime_minutes?: number;
  min_seasons?: number;
  max_seasons?: number;
  anime_filter?: RequestAutoRuleAnimeFilter;
  include_genres?: string[];
  exclude_genres?: string[];
  include_certifications?: string[];
  exclude_certifications?: string[];
  include_actors?: string[];
  include_directors?: string[];
  include_studios?: string[];
  include_keywords?: string[];
  exclude_keywords?: string[];
  release_statuses?: string[];
}

export interface RequestAutoEvalResult {
  checked: number;
  approved: number;
  declined: number;
  skipped: number;
}

export interface RequestAutoPreviewMatch {
  request_id: string;
  title: string;
  year?: number | null;
  media_type: string;
  requester_username: string;
  matched_rule_id?: string;
  matched_rule_name?: string;
  matched_rule_enabled?: boolean;
  action: "approve" | "decline" | "manual" | string;
  matched_reasons?: string[] | null;
  metadata_summary?: string;
}

export interface RequestAutoPreviewResult {
  items: RequestAutoPreviewMatch[] | null;
}

// --- HH-07: Shared Versioned Effective Policy Explanation ---

export type EffectivePolicyStatusKind = "allowed" | "blocked" | "degraded";

export type EffectivePolicyReasonCode =
  | "allowed"
  | "account_disabled"
  | "frozen"
  | "bedtime"
  | "daily_limit"
  | "weekend_limit"
  | "weekly_limit"
  | "pool_full"
  | "history_degraded"
  | "unknown"
  | string;

export type EffectivePolicyFreshness = "live" | "cached" | "degraded" | string;

export type EffectivePolicyNextAction =
  | "none"
  | "ask_extra_time"
  | "view_my_devices"
  | "end_pause"
  | "retry"
  | string;

export interface EffectivePolicyStatus {
  version: number;
  status: EffectivePolicyStatusKind;
  reason_code: EffectivePolicyReasonCode;
  headline: string;
  detail: string;
  evaluated_at: string;
  timezone: string;
  freshness: EffectivePolicyFreshness;
  remaining_minutes: number | null;
  next_transition_at?: string | null;
  next_transition_label?: string;
  extra_time_helps: boolean;
  extra_time_caveat?: string;
  next_action: EffectivePolicyNextAction;
  next_action_label?: string;
  applicable_rule_count: number;
  blocking_rule_id?: string;
  correlation_id: string;
}

// --- HH-01: People-First Household Dashboard & Profile-Scoped Quick Actions ---

export interface HouseholdCapabilities {
  can_operate_daily: boolean;
  can_manage_structure: boolean;
  can_stop_streams: boolean;
  finish_episode_supported: boolean;
}

export interface HouseholdActiveSession {
  session_id: string;
  media_item_id?: string;
  title: string;
  media_type?: string;
  device_id?: string;
  device_name: string;
  device_category?: DeviceCategory | string;
  state: "playing" | "paused" | string;
  is_transcoding: boolean;
  controllable: boolean;
  remaining_seconds?: number;
}

export interface PersonFreezeView {
  until: string;
  indefinite?: boolean;
  until_label: string;
  reason?: string;
  actor_username?: string;
  scope: "person" | "rule" | string;
}

export interface HouseholdPersonCard {
  target_key: string;
  user_id: number;
  username: string;
  profile_id?: string;
  profile_name?: string;
  display_name: string;
  is_child: boolean;
  is_primary_profile: boolean;
  account_role: "manager" | "helper" | "member" | string;
  account_enabled: boolean;
  sub_bin_id?: number;
  sub_bin_name?: string;
  shared_account: boolean;
  watching: HouseholdActiveSession[] | null;
  effective_policy?: EffectivePolicyStatus | null;
  has_time_rules: boolean;
  active_freeze?: PersonFreezeView | null;
  today_bonus_minutes: number;
  can_quick_grant_time: boolean;
  can_quick_pause: boolean;
  can_stop_live: boolean;
}

export interface HouseholdPendingMediaRequest {
  id: string;
  user_id: number;
  username: string;
  title: string;
  media_type?: string;
  year?: number;
  created_at?: string;
}

export interface HouseholdPendingApprovals {
  pending_count: number;
  asks: MemberAsk[] | null;
  media_requests: HouseholdPendingMediaRequest[] | null;
}

export interface HouseholdAlert {
  id: string;
  kind: "failed_pass" | "mirror_cleanup" | "history_degraded" | "persistence_warning" | string;
  severity: "warning" | "error" | string;
  title: string;
  detail: string;
  action?: string;
}

export interface HouseholdCapacitySummary {
  active_streams: number;
  max_streams: number;
  active_transcodes: number;
  max_transcodes: number;
  paused_streams: number;
  allocated_streams: number;
  allocated_transcodes: number;
  member_count: number;
  max_accounts: number;
  stream_priority: number;
  eviction_policy: string;
}

export interface HouseholdSummary {
  bin_id: string;
  bin_name: string;
  bin_revision: number;
  observed_at: string;
  freshness: EffectivePolicyFreshness;
  viewer_role: "admin" | "manager" | "helper" | string;
  read_only: boolean;
  capabilities: HouseholdCapabilities;
  service_status?: HouseholdServiceStatus | null;
  movie_nights?: MovieNightEvent[] | null;
  finish_exceptions?: FinishCurrentItemException[] | null;
  people: HouseholdPersonCard[] | null;
  pending_approvals: HouseholdPendingApprovals;
  needs_attention: HouseholdAlert[] | null;
  capacity: HouseholdCapacitySummary;
}

export type HouseholdQuickActionKind = "add_time" | "pause" | "unpause";

export interface HouseholdQuickActionInput {
  user_id: number;
  profile_id?: string;
  action: HouseholdQuickActionKind;
  minutes?: number;
  note?: string;
  operation_id?: string;
}

export interface HouseholdQuickActionResult {
  person: HouseholdPersonCard;
  affected_scope_label: string;
  message: string;
  caveat?: string;
  operation_id: string;
  deduplicated?: boolean;
}

// --- HH-02: Simple Family Routines Over Time Controls ---

export interface RoutineTarget {
  user_id: number;
  profile_id?: string;
  display_name?: string;
}

export interface FamilyRoutine {
  id: string;
  name: string;
  version: number;
  enabled: boolean;
  timezone: string;
  targets: RoutineTarget[] | null;
  school_nights: number[] | null;
  wake_time: string;
  school_bedtime?: string;
  weekend_bedtime?: string;
  daily_limit_minutes: number;
  weekend_limit_minutes: number;
  grace_minutes: number;
  rule_ids?: string[] | null;
  created_at: string;
  updated_at: string;
  plain_summary?: string;
}

export interface FamilyRoutineTargetInput {
  user_id: number;
  profile_id?: string;
}

export interface FamilyRoutineInput {
  name: string;
  enabled?: boolean;
  timezone: string;
  targets: FamilyRoutineTargetInput[];
  school_nights?: number[];
  wake_time?: string;
  school_bedtime?: string;
  weekend_bedtime?: string;
  daily_limit_minutes: number;
  weekend_limit_minutes: number;
  grace_minutes?: number;
}

export interface RoutineConflictWarning {
  rule_id: string;
  rule_name: string;
  target_name: string;
  severity: "warning" | "info" | string;
  message: string;
}

export interface RoutineAffectedPerson {
  target_key: string;
  user_id: number;
  username: string;
  profile_id?: string;
  profile_name?: string;
  display_name: string;
  is_child: boolean;
  shared_account: boolean;
  effective_policy: EffectivePolicyStatus;
  school_night_note?: string;
  weekend_note?: string;
}

export interface FamilyRoutinePreviewInput {
  routine: FamilyRoutineInput;
  routine_id?: string;
  user_id?: number;
  profile_id?: string;
  date?: string;
  time?: string;
  timezone?: string;
}

export interface FamilyRoutinePreviewResult {
  plain_summary: string;
  timezone: string;
  evaluated_at: string;
  affected_people: RoutineAffectedPerson[] | null;
  focused_person?: RoutineAffectedPerson | null;
  conflicts: RoutineConflictWarning[] | null;
  bonus_interaction_note: string;
}

// --- HH-04: Shared Household Approval Inbox, Receipts & In-App Notifications ---

export type RequestModerationMode = "direct" | "two_stage_preapproval";

export type ReceiptItemKind =
  | "extra_time_ask"
  | "title_pass_ask"
  | "reward_request_ask"
  | "media_request";

export type ReceiptDecision = "approved" | "preapproved" | "declined" | "cancelled";

export interface DecisionReceipt {
  id: string;
  operation_id?: string;
  item_kind: ReceiptItemKind | string;
  item_id: string;
  subject: string;
  target_user_id: number;
  target_username?: string;
  target_profile_id?: string;
  target_profile_name?: string;
  decision: ReceiptDecision | string;
  decided_by_user_id: number;
  decided_by_username: string;
  decided_at: string;
  reply_note?: string;
  effective_result: string;
  caveat?: string;
  still_effective: boolean;
}

export interface HouseholdInboxItem {
  id: string;
  item_kind: ReceiptItemKind | string;
  status: "pending" | ReceiptDecision | string;
  title: string;
  subtitle?: string;
  requester_user_id: number;
  requester_username: string;
  profile_id?: string;
  profile_name?: string;
  note?: string;
  requested_minutes?: number;
  duration_hours?: number;
  reward_preset_label?: string;
  approved_minutes?: number;
  credited_minutes?: number;
  current_bank_balance?: number;
  max_bank_balance?: number;
  content_rating?: string;
  media_type?: string;
  media_year?: number;
  created_at: string;
  can_decide: boolean;
  receipt?: DecisionReceipt | null;
  ask?: MemberAsk | null;
  media_request?: BinRequestView | null;
}

export interface HouseholdInboxView {
  bin_id: string;
  moderation_mode: RequestModerationMode | string;
  pending_count: number;
  pending_asks: number;
  pending_media: number;
  resolved_count: number;
  items: HouseholdInboxItem[] | null;
  receipts: DecisionReceipt[] | null;
}

export interface InAppNotification {
  id: string;
  bin_id: string;
  bin_name?: string;
  dedupe_key: string;
  recipient_user_id: number;
  recipient_profile_id?: string;
  requires_role?: string;
  category: "approval_needed" | "request_outcome" | string;
  title: string;
  body: string;
  lock_screen_preview: string;
  deep_link?: string;
  item_kind?: string;
  item_id?: string;
  created_at: string;
  read_at?: string | null;
}

export interface NotificationFeedView {
  unread_count: number;
  items: InAppNotification[] | null;
}

export interface NotificationPreferences {
  in_app_approvals: boolean;
  request_outcomes: boolean;
  quiet_hours_active: boolean;
  quiet_hours_start?: string;
  quiet_hours_end?: string;
  show_title_preview?: boolean;
  updated_at?: string;
}

// --- HH-13: Resumable Family Setup & Role-Bound Invites ---

export interface SetupChecklistStep {
  key: string;
  title: string;
  detail: string;
  completed: boolean;
  optional?: boolean;
}

export interface SetupSeatSummary {
  used_accounts: number;
  pending_invites: number;
  enabled_code_uses: number;
  reserved_seats: number;
  max_accounts: number;
  remaining_seats: number;
  unlimited: boolean;
}

export interface SetupProgressSummary {
  completed_steps: number;
  total_steps: number;
  ready: boolean;
}

export interface BinSetupChecklistView {
  bin_id: string;
  dismissed: boolean;
  no_child_routines_needed: boolean;
  completed_steps: number;
  total_steps: number;
  ready: boolean;
  steps: SetupChecklistStep[] | null;
  seat_summary: SetupSeatSummary;
  pending_helper_invites: number;
  adult_count: number;
  profile_count: number;
  child_profile_count: number;
  updated_at?: string | null;
}

export interface BinSetupChecklistUpdateInput {
  dismissed?: boolean;
  no_child_routines_needed?: boolean;
  mark_routine_reviewed?: boolean;
  mark_approval_tested?: boolean;
}

export interface BinInviteMeta {
  invite_id: string;
  bin_id: string;
  target_email?: string;
  intended_role: "" | "member" | "helper" | string;
  access_group_id: number;
  created_by_user_id: number;
  created_at: string;
  expires_at?: string | null;
  revoked_at?: string | null;
  claimed_at?: string | null;
  claimed_by_user_id?: number;
}

export interface CompleteHelperInviteResult {
  invite_id: string;
  user_id: number;
  username: string;
  role: string;
  status: "activated" | "already_activated" | string;
}

// --- HH-14: Simplified Sectioned My Bin Endpoints ---

export interface MemberQuickCapabilities {
  can_ask_extra_time: boolean;
  extra_time_caveat?: string;
  can_ask_title_pass: boolean;
  can_redeem_time_bank: boolean;
  can_request_reward?: boolean;
  reward_presets?: string[] | null;
  redeem_step_minutes?: number;
  bank_balance_minutes?: number;
}

export interface MyBinStatusView {
  bin: BinSummary;
  manager_names: string[] | null;
  helper_names?: string[] | null;
  member: AdminUser;
  sub_group_name: string;
  profile_id?: string;
  profile_name?: string;
  is_primary_profile: boolean;
  is_child_profile: boolean;
  service_status?: HouseholdServiceStatus | null;
  effective_policy?: EffectivePolicyStatus | null;
  time_statuses?: MemberTimeStatus[] | null;
  time_bank?: MemberHubTimeBankView | null;
  quick_actions: MemberQuickCapabilities;
  latest_receipt?: DecisionReceipt | null;
  my_receipts?: DecisionReceipt[] | null;
  my_asks?: MemberAsk[] | null;
  active_passes?: TimedPassView[] | null;
  new_this_week?: NewArrivalItem[] | null;
  onboarding?: MemberOnboardingView | null;
}

export interface MyBinLibraryView {
  bin: BinSummary;
  member: AdminUser;
  sub_group_name: string;
  profile_id?: string;
  profile_name?: string;
  is_primary_profile: boolean;
  pool_active_streams: number;
  pool_max_streams: number;
  pool_active_transcodes: number;
  pool_max_transcodes: number;
  collections: MemberHubCollection[] | null;
  home_layout_available: boolean;
  home_layout_applied_at?: string;
  home_layout_source?: string;
  home_layout_apply_mode?: HomeApplyMode;
  transcode_tip?: TranscodeCoachTip | null;
  rewind?: MemberRewind | null;
}

// --- HH-05: Media-Request Progress, Follow Subscriptions & Playable Readiness ---

export type RequestProgressStage =
  | "waiting_family_approval"
  | "waiting_server_approval"
  | "getting_title"
  | "partially_available"
  | "ready"
  | "declined"
  | "failed"
  | "cancelled"
  | "status_unavailable";

export interface RequestProgressInfo {
  stage: RequestProgressStage | string;
  stage_label: string;
  stage_detail: string;
  step_index: number;
  total_steps: number;
  playable: boolean;
  playable_url?: string;
  content_id?: string;
  next_action?: string;
}

export interface RequestSubscription {
  id: string;
  request_id?: string;
  canonical_media_key: string;
  media_type?: string;
  title?: string;
  season_scope?: string;
  user_id: number;
  profile_id?: string;
  profile_name?: string;
  created_at: string;
  notified_ready_at?: string | null;
  last_known_stage?: string;
}

export interface MyBinRequestItem {
  request_id?: string;
  canonical_media_key: string;
  title: string;
  media_type: string;
  tmdb_id?: number;
  year?: number | null;
  season_scope?: string;
  content_rating?: string;
  created_at?: string;
  is_own_request: boolean;
  is_household_shared: boolean;
  is_following: boolean;
  subscription_id?: string;
  follower_count: number;
  progress: RequestProgressInfo;
  playable_url?: string;
}

export interface MyBinRequestsView {
  bin_id: string;
  moderation_mode: RequestModerationMode | string;
  profile_id?: string;
  profile_name?: string;
  is_primary_profile: boolean;
  is_child_profile: boolean;
  my_requests: MyBinRequestItem[] | null;
  household_active: MyBinRequestItem[] | null;
  subscriptions: RequestSubscription[] | null;
}

export interface FollowRequestInput {
  request_id?: string;
  canonical_media_key?: string;
  title?: string;
  media_type?: string;
  season_scope?: string;
}

// --- HH-06: Member-Safe My Devices & Active-Playback View ---

export interface MemberActivePlaybackItem {
  session_id: string;
  title: string;
  media_type?: string;
  profile_id?: string;
  profile_name?: string;
  device_key: string;
  device_name: string;
  client_name?: string;
  device_category: string;
  state: "playing" | "paused" | string;
  started_at?: string;
  can_stop: boolean;
}

export interface MemberLoginSessionItem {
  id: string;
  device_name: string;
  device_platform?: string;
  created_at?: string;
  last_seen_at?: string;
  expires_at?: string;
  is_current: boolean;
  can_sign_out: boolean;
}

export interface MemberKnownDeviceItem {
  device_key: string;
  display_name: string;
  raw_name: string;
  nickname?: string;
  category: string;
  category_label: string;
  last_seen_at?: string;
  can_forget_nickname: boolean;
  can_rename: boolean;
}

export interface MemberDevicesCapabilities {
  can_stop_own_playback: boolean;
  can_sign_out_devices: boolean;
  sign_out_unavailable_reason?: string;
  can_manage_device_names: boolean;
  is_primary_profile: boolean;
}

export interface MemberDevicesPageInfo {
  limit: number;
  offset: number;
  total: number;
  has_more: boolean;
}

export interface MemberDevicesView {
  bin_id: string;
  profile_id?: string;
  profile_name?: string;
  is_primary_profile: boolean;
  capabilities: MemberDevicesCapabilities;
  active_playback: MemberActivePlaybackItem[] | null;
  login_sessions: MemberLoginSessionItem[] | null;
  known_devices: MemberKnownDeviceItem[] | null;
  login_page: MemberDevicesPageInfo;
  devices_page: MemberDevicesPageInfo;
}

export interface MemberStopPlaybackResult {
  session_id: string;
  stopped: boolean;
  already_ended?: boolean;
  message: string;
}

export interface MemberSignOutInput {
  login_session_id?: string;
  all_other_devices?: boolean;
}

export interface MemberSignOutSelfResult {
  revoked_count: number;
  signed_out_current?: boolean;
  already_signed_out?: boolean;
  message: string;
}

export interface MemberDeviceNicknameResult {
  device_key: string;
  display_name: string;
  nickname?: string;
  nickname_cleared?: boolean;
  auth_revoked: boolean;
  message: string;
}

// --- HH-16: Connected Family Shelves & Permission-Filtered Home Screen Preview ---

export type FamilyShelfTargetScopeKind = "bin" | "sub_group" | "user" | "profile" | "profiles";

export interface FamilyShelfPreviewInput {
  source_collection_id: string;
  source_user_id?: number;
  source_profile_id?: string;
  target_scope_kind: FamilyShelfTargetScopeKind;
  target_group_id?: number;
  target_user_id?: number;
  target_profile_id?: string;
  target_profile_mode?: CollectionTargetProfileMode;
  target_profile_keys?: string[];
  pin_to_home: boolean;
}

export interface FamilyShelfShareInput extends FamilyShelfPreviewInput {
  expected_preview_version?: string;
}

export interface FamilyShelfRecipientPreview {
  user_id: number;
  username: string;
  profile_id: string;
  profile_name: string;
  display_name: string;
  is_child: boolean;
  max_content_rating?: string;
  included_count: number;
  skipped_count: number;
  unverified_count?: number;
  skipped_reasons?: string[] | null;
  skipped_titles?: string[] | null;
  has_custom_home_layout: boolean;
  home_layout_source?: string;
  home_layout_note?: string;
  home_rows_before: string[] | null;
  home_rows_after: string[] | null;
}

export interface FamilyShelfPreview {
  bin_id: string;
  source_collection_id: string;
  collection_title: string;
  total_items: number;
  pin_to_home: boolean;
  active_schedule_name?: string;
  preview_version: string;
  affected_people: FamilyShelfRecipientPreview[] | null;
  total_recipients: number;
  total_included_items: number;
  total_skipped_items: number;
  total_unverified_items?: number;
  custom_layout_affected: number;
}

export interface FamilyShelfRecipientOutcome {
  user_id: number;
  username: string;
  profile_id: string;
  profile_name: string;
  display_name: string;
  synced_items: number;
  skipped_items: number;
  skipped_reasons?: string[] | null;
  mirror_ok: boolean;
  mirror_error?: string;
  home_pinned: boolean;
  home_error?: string;
}

export interface FamilyShelfShareResult {
  bin_collection_id: string;
  collection_title: string;
  total_items: number;
  pin_to_home: boolean;
  home_scope_label?: string;
  partial_failure: boolean;
  synced_count: number;
  failed_count: number;
  home_applied_count: number;
  home_failed_count: number;
  retry_collection_id?: string;
  recipients: FamilyShelfRecipientOutcome[] | null;
}

// --- HH-17: Operational Household Activity Feed & Safe Compensating Actions ---

export interface HouseholdActivityEvent {
  id: string;
  operation_id?: string;
  category: "time" | "pause" | "approval" | "pass" | "shelf" | "member" | "household" | string;
  actor_user_id?: number;
  actor_username: string;
  target_user_id?: number;
  target_profile_id?: string;
  target_display_name: string;
  summary: string;
  detail?: string;
  timestamp: string;
  status:
    | "active"
    | "completed"
    | "expired"
    | "revoked"
    | "declined"
    | "failed"
    | "needs_attention"
    | string;
  status_label: string;
  expires_at?: string;
  can_undo: boolean;
  undo_action?: "end_freeze" | "revoke_pass" | string;
  undo_label?: string;
}

export interface HouseholdOperationalSummary {
  approvals_count: number;
  extra_time_count: number;
  pauses_count: number;
  passes_granted_count: number;
  needs_attention_count: number;
}

export interface HouseholdActivityFeedView {
  bin_id: string;
  events: HouseholdActivityEvent[] | null;
  next_cursor?: string;
  has_more: boolean;
  weekly_summary: HouseholdOperationalSummary;
}

export interface HouseholdActivityUndoResult {
  event_id: string;
  undo_action: string;
  undone: boolean;
  already_undone?: boolean;
  message: string;
}

// --- HH-18: Household Service Health & Scheduled Maintenance Notices ---

export interface WatchdogHealth {
  enforcement_suspended?: boolean;
  missing_permissions?: string[];
  status: "healthy" | "stale" | "degraded" | "idle" | string;
  running: boolean;
  interval_seconds: number;
  last_tick_at?: string;
  age_seconds?: number;
  stale_threshold_seconds: number;
  last_error?: string;
  last_error_at?: string;
}

export interface ExpiryReconciliationHealth {
  status: "healthy" | "degraded" | string;
  revert_failed_passes: number;
  overdue_applying_passes: number;
  pending_mirror_cleanups: number;
  pending_guests: number;
  pending_detached_lifecycles: number;
}

export interface StorageHealth {
  status: "healthy" | "degraded" | string;
  audit_write_failures: number;
  maintenance_write_failures: number;
  last_persistence_error?: string;
  last_persistence_error_at?: string;
}

export interface UpstreamSiloHealth {
  status: "healthy" | "degraded" | "unconfigured" | string;
  configured: boolean;
  last_success_at?: string;
  last_error?: string;
  last_error_at?: string;
  history_degraded?: boolean;
}

export interface PlaybackAdmissionHealth {
  supported: boolean;
  mode: "pre_play_hook" | "watchdog_only" | string;
  note: string;
}

export interface TitleUnlockRecovery {
  active_count: number;
  pending_count: number;
  items: {
    pass_id: string;
    bin_id: string;
    username: string;
    profile_name: string;
    title_name: string;
    expires_at: string;
    pending_cleanup: boolean;
  }[];
}

export interface ServiceHealthSummary {
  title_unlock_recovery?: TitleUnlockRecovery;
  overall_status: "healthy" | "degraded" | "stale" | string;
  observed_at: string;
  plugin_version: string;
  watchdog: WatchdogHealth;
  expiry_reconciliation: ExpiryReconciliationHealth;
  storage: StorageHealth;
  upstream_silo: UpstreamSiloHealth;
  playback_admission: PlaybackAdmissionHealth;
  active_notice_count: number;
  scheduled_notice_count: number;
  open_support_reports: number;
  server_capabilities?: ServerCapabilities;
}

export interface MaintenanceNoticeView {
  id: string;
  revision: number;
  title: string;
  message: string;
  starts_at: string;
  ends_at: string;
  timezone: string;
  audience_bin_ids?: string[] | null;
  status: "scheduled" | "active" | "cancelled" | string;
  effective_state: "scheduled" | "active" | "expired" | "cancelled" | string;
  window_label: string;
  created_by_username: string;
  created_at: string;
  updated_at: string;
}

export interface MaintenanceNoticeInput {
  title: string;
  message: string;
  starts_at: string;
  ends_at: string;
  timezone: string;
  audience_bin_ids?: string[];
}

export interface PublicMaintenanceNotice {
  id: string;
  revision: number;
  title: string;
  message: string;
  starts_at: string;
  ends_at: string;
  timezone: string;
  window_label: string;
  effective_state: "active" | "upcoming" | string;
  informational: boolean;
}

export interface HouseholdServiceStatus {
  overall_status: "healthy" | "degraded" | string;
  controls_degraded: boolean;
  degraded_message?: string;
  observed_at: string;
  notices: PublicMaintenanceNotice[] | null;
  admission_mode: "pre_play_hook" | "watchdog_only" | string;
}

// --- HH-19: Holiday & One-Day Routine Exceptions ---

export interface RoutineExceptionView {
  id: string;
  operation_id?: string;
  name: string;
  targets: RoutineTarget[] | null;
  timezone: string;
  start_date: string;
  end_date: string;
  override_schedule: boolean;
  wake_time?: string;
  bedtime?: string;
  override_budget: boolean;
  daily_limit_minutes: number;
  use_weekend_routine: boolean;
  created_by_username: string;
  created_at: string;
  cancelled_at?: string | null;
  status: "upcoming" | "active" | "expired" | "cancelled" | string;
  return_to_normal_date: string;
  plain_summary: string;
}

export interface RoutineExceptionInput {
  name: string;
  operation_id?: string;
  targets: FamilyRoutineTargetInput[];
  timezone?: string;
  start_date: string;
  end_date: string;
  override_schedule: boolean;
  wake_time?: string;
  bedtime?: string;
  override_budget: boolean;
  daily_limit_minutes: number;
  use_weekend_routine: boolean;
}

// --- HH-20: Playback Help & Redacted Diagnostic Summary ---

export interface DiagnosticSummary {
  correlation_id: string;
  plugin_version: string;
  evaluated_at: string;
  policy_status: string;
  policy_reason_code: string;
  policy_headline: string;
  freshness: string;
  service_health_status: string;
  optional_device_label?: string;
  optional_title_label?: string;
  active_maintenance_title?: string;
}

export interface PlaybackHelpDiagnosis {
  known_cause: string;
  known_cause_headline: string;
  known_cause_detail: string;
  next_action: string;
  next_action_label?: string;
  active_maintenance?: PublicMaintenanceNotice | null;
  effective_policy: EffectivePolicyStatus;
  diagnostic: DiagnosticSummary;
}

export interface SupportReport {
  id: string;
  idempotency_key?: string;
  bin_id: string;
  bin_name: string;
  reporter_user_id: number;
  reporter_username: string;
  reporter_profile_id?: string;
  reporter_profile_name?: string;
  description?: string;
  diagnostic: DiagnosticSummary;
  status: string;
  created_at: string;
}

export interface SupportReportSubmitInput {
  correlation_id?: string;
  description?: string;
  include_device_label: boolean;
  include_title_label: boolean;
  device_label?: string;
  title_label?: string;
  idempotency_key?: string;
}

export interface SupportReportSubmitResult {
  report: SupportReport;
  deduplicated?: boolean;
}

// --- HH-03 & HH-09: Finish Current Item Exceptions & Bounded Movie Nights ---

export interface FinishCurrentItemException {
  id: string;
  operation_id?: string;
  bin_id: string;
  user_id: number;
  username?: string;
  profile_id?: string;
  profile_name?: string;
  media_item_id: string;
  media_title?: string;
  session_id?: string;
  device_id?: string;
  playback_lineage_id?: string;
  status: "active" | "consumed" | "revoked" | "expired" | string;
  granted_by_user_id: number;
  granted_by_username: string;
  granted_at: string;
  max_end_at: string;
  consumed_at?: string | null;
  revoked_at?: string | null;
  revoked_by_username?: string;
}

export interface FinishCurrentItemCreateInput {
  user_id: number;
  profile_id?: string;
  media_item_id?: string;
  media_title?: string;
  session_id?: string;
  device_id?: string;
  playback_lineage_id?: string;
  max_end_at?: string;
  duration_minutes?: number;
  operation_id?: string;
}

export interface MovieNightRecipient {
  user_id: number;
  username?: string;
  profile_id?: string;
  profile_name?: string;
  display_name?: string;
  time_relaxed: boolean;
  title_unlocked: boolean;
  timed_pass_id?: string;
  status: "active" | "failed" | "revoked" | "expired" | string;
  error?: string;
}

export interface MovieNightEvent {
  id: string;
  operation_id?: string;
  bin_id: string;
  title: string;
  media_item_id: string;
  media_title: string;
  media_type?: string;
  content_rating?: string;
  unlock_title: boolean;
  timezone: string;
  starts_at: string;
  ends_at: string;
  status: "active" | "ended" | "cancelled" | string;
  recipients: MovieNightRecipient[] | null;
  created_by_user_id: number;
  created_by_username: string;
  created_at: string;
  ended_at?: string | null;
  ended_by_username?: string;
}

export interface MovieNightPreviewInput {
  media_item_id: string;
  title_hint?: string;
  targets: FamilyRoutineTargetInput[];
  ends_at?: string;
  duration_minutes?: number;
  unlock_title: boolean;
}

export interface MovieNightRecipientPreview {
  user_id: number;
  username: string;
  profile_id?: string;
  profile_name?: string;
  display_name: string;
  is_child: boolean;
  included: boolean;
  ineligible_reason?: string;
  time_restriction: string;
  needs_title_unlock: boolean;
  already_permitted: boolean;
  title_access_effect: string;
}

export interface MovieNightPreviewResult {
  media_item_id: string;
  media_title: string;
  media_type?: string;
  content_rating?: string;
  ends_at: string;
  ends_at_label: string;
  timezone: string;
  unlock_title: boolean;
  summary: string;
  distinction_note: string;
  recipients: MovieNightRecipientPreview[] | null;
}

export interface MovieNightCreateInput {
  title?: string;
  media_item_id: string;
  title_hint?: string;
  targets: FamilyRoutineTargetInput[];
  ends_at?: string;
  duration_minutes?: number;
  unlock_title: boolean;
  idempotency_key?: string;
  operation_id?: string;
}

// --- Server-Wide Variable Terminology Engine ---

export type TerminologyPreset = "silo_farm" | "generic" | "custom";
export type TerminologyBasePreset = "silo_farm" | "generic";

export interface TerminologyTerms {
  group_singular: string;
  group_plural: string;
  subgroup_singular: string;
  subgroup_plural: string;
  manager_role: string;
  helper_role: string;
  schedules: string;
  schedule_closed: string;
  date_exception: string;
  pass_singular: string;
  pass_plural: string;
  group_watch_pass: string;
  guest_pass: string;
  time_bank: string;
  reward: string;
  collection_singular: string;
  collection_plural: string;
  new_arrivals: string;
  insights: string;
  activity_feed: string;
  broadcast: string;
  capacity: string;
  approval_inbox: string;
}

export interface TerminologyConfig {
  preset: TerminologyPreset;
  base_preset: TerminologyBasePreset;
  custom?: Partial<TerminologyTerms>;
  updated_at?: string | null;
  updated_by?: string;
}

export interface ResolvedTerminology {
  preset: TerminologyPreset;
  base_preset: TerminologyBasePreset;
  terms: TerminologyTerms;
  updated_at?: string | null;
  updated_by?: string;
}

export interface OwnerTerminologyResponse {
  config: TerminologyConfig;
  resolved: ResolvedTerminology;
  presets: Record<TerminologyBasePreset, TerminologyTerms>;
}

export interface TerminologyUpdateInput {
  preset: TerminologyPreset;
  base_preset?: TerminologyBasePreset;
  custom?: Partial<TerminologyTerms>;
}
