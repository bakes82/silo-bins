import type {
  TitleUnlockRecovery,
  AccessGroup,
  AdminUser,
  BootstrapResponse,
  CatalogItem,
  CollectionDeleteResult,
  CrossBinDemandApproveResult,
  GuestPassCreateInput,
  GuestPassResult,
  HomeLayoutPushResult,
  HomeLayoutSaveInput,
  HomeLayoutView,
  HouseholdQuickActionInput,
  HouseholdQuickActionResult,
  HouseholdSummary,
  InsightsRange,
  InvitationDelivery,
  InviteCode,
  LifecycleSweepResult,
  ManagerRole,
  MemberAsk,
  MemberAskCreateInput,
  MemberAskResolveInput,
  MemberCreateInput,
  MemberHubView,
  MemberLifecycleInput,
  MemberLoginSessionsView,
  MemberOnboardingView,
  MemberSignOutResult,
  MemberUpdateInput,
  OwnerOverview,
  OwnerTerminologyResponse,
  Bin,
  BinActivityQuery,
  BinActivityView,
  BinBroadcastInput,
  BinBroadcastResult,
  BinDeviceAlertSettingsInput,
  BinDeviceRecord,
  BinDevicesView,
  BinDeviceUpdateInput,
  BinInput,
  BinInsightsView,
  BinInviteCodeCreateInput,
  BinInviteCodeUpdateInput,
  BinInviteCreateInput,
  BinInvitesView,
  BinLibrary,
  BinLifecyclePolicyInput,
  BinLifecyclePolicyResult,
  BinLiveStatus,
  BinMemberProfileOption,
  BinMemberView,
  BinOnboardingConfig,
  BinOverview,
  BinSetupChecklistUpdateInput,
  BinSetupChecklistView,
  BinTemplate,
  BinTemplateInput,
  BinTimeBankView,
  BinTimeControlsView,
  BinWebhooksView,
  CompleteHelperInviteResult,
  FamilyRoutine,
  FamilyRoutineInput,
  FamilyRoutinePreviewInput,
  FamilyRoutinePreviewResult,
  FamilyShelfPreview,
  FamilyShelfPreviewInput,
  FamilyShelfShareInput,
  FamilyShelfShareResult,
  FinishCurrentItemCreateInput,
  FinishCurrentItemException,
  FollowRequestInput,
  HouseholdActivityFeedView,
  HouseholdActivityUndoResult,
  HouseholdInboxView,
  HouseholdServiceStatus,
  MaintenanceNoticeInput,
  MaintenanceNoticeView,
  MemberDeviceNicknameResult,
  MemberDevicesView,
  MemberSignOutInput,
  MemberSignOutSelfResult,
  MemberStopPlaybackResult,
  MovieNightCreateInput,
  MovieNightEvent,
  MovieNightPreviewInput,
  MovieNightPreviewResult,
  MyBinLibraryView,
  MyBinRequestsView,
  MyBinStatusView,
  NotificationFeedView,
  NotificationPreferences,
  PlaybackHelpDiagnosis,
  ProfileCreateInput,
  ProfileUpdateInput,
  RequestAutoEvalResult,
  RequestAutoPreviewResult,
  RequestAutoRule,
  RequestAutoRuleInput,
  RequestSubscription,
  RoutineExceptionInput,
  RoutineExceptionView,
  ScheduledHomeLayout,
  ServerCapabilities,
  ScheduledHomeLayoutInput,
  ScopedHomeLayoutUpsertInput,
  ScreenTimeBankConfig,
  ServiceHealthSummary,
  SharedCollection,
  SharedCollectionInput,
  SourceCollectionItem,
  SourceCollectionShareInput,
  SubBinInput,
  SupportReport,
  SupportReportSubmitInput,
  SupportReportSubmitResult,
  TerminologyUpdateInput,
  TimeBankAdjustInput,
  TimeBankRedeemInput,
  TimeControlsEnforceResult,
  TimedPassCreateInput,
  TimedPassPreview,
  TimedPassView,
  TimeRuleInput,
  TimeRuleLogView,
  TimeRuleStatus,
  UserProfile,
  WebhookDestinationInput,
  WebhookDestinationMutationResult,
  WebhookTestResult,
  WeeklyDigestSendResult,
} from "@/types";

export const BASE =
  window.location.pathname.match(/^(\/api(?:\/v2\/plugin-content)?\/plugins\/[^/]+)/)?.[1] ?? "";

export class ApiError extends Error {
  readonly status: number;
  readonly data?: Record<string, unknown>;

  constructor(status: number, message: string, data?: Record<string, unknown>) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.data = data;
  }
}

export class SessionExpiredError extends ApiError {
  constructor(message = "Session expired") {
    super(401, message);
    this.name = "SessionExpiredError";
  }
}

type SessionListener = () => void;
const sessionListeners = new Set<SessionListener>();

export function onSessionExpired(listener: SessionListener): () => void {
  sessionListeners.add(listener);
  return () => {
    sessionListeners.delete(listener);
  };
}

function notifySessionExpired() {
  for (const listener of sessionListeners) {
    listener();
  }
}

// A denial can mean plugin grants changed while this page was open. Consumers
// refresh their capability snapshot; the denied operation itself is never replayed.
const permissionDeniedListeners = new Set<() => void>();
export function onPermissionDenied(listener: () => void): () => void {
  permissionDeniedListeners.add(listener);
  return () => {
    permissionDeniedListeners.delete(listener);
  };
}

export async function apiFetch<T>(
  path: string,
  options: Omit<RequestInit, "body"> & { body?: unknown } = {},
): Promise<T> {
  const { body, headers: extraHeaders, ...rest } = options;
  const headers = new Headers(extraHeaders);
  headers.set("Accept", "application/json");
  if (body !== undefined) {
    headers.set("Content-Type", "application/json");
  }

  const res = await fetch(`${BASE}${path}`, {
    ...rest,
    credentials: "same-origin",
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });

  if (res.status === 401) {
    notifySessionExpired();
    throw new SessionExpiredError("Your Silo plugin session has expired.");
  }

  if (
    res.status === 403 &&
    !["/api/bootstrap", "/api/owner/scopes", "/api/owner/scopes/refresh"].includes(
      path.split("?")[0],
    )
  ) {
    for (const listener of permissionDeniedListeners) listener();
  }

  if (res.status === 204) {
    return undefined as T;
  }

  const text = await res.text();
  let parsed: unknown = null;
  if (text.trim().length > 0) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = null;
    }
  }

  if (!res.ok) {
    const errObj = parsed as (Record<string, unknown> & {
      error?: string;
      detail?: string;
      message?: string;
    }) | null;
    const message =
      errObj?.error || errObj?.detail || errObj?.message || `Request failed (${res.status})`;
    throw new ApiError(res.status, message, errObj ?? undefined);
  }

  return parsed as T;
}

export function isAbortError(err: unknown): boolean {
  if (err instanceof DOMException && err.name === "AbortError") return true;
  return typeof err === "object" && err !== null && (err as { name?: string }).name === "AbortError";
}

export function getErrorMessage(err: unknown, fallback = "Something went wrong."): string {
  if (err instanceof Error && err.message) return err.message;
  return fallback;
}

/**
 * Keeps Silo's 5-minute plugin launch cookie alive while the tab is open.
 * Uses a lightweight GET /api/keepalive endpoint (zero upstream Silo scans)
 * scheduled sequentially after completion with AbortController cancellation.
 */
export function startSessionHeartbeat(): () => void {
  const INTERVAL_MS = 120_000;
  let lastPing = Date.now();
  let stopped = false;
  let inFlight = false;
  let timer: number | null = null;
  let controller: AbortController | null = null;

  const clearTimer = () => {
    if (timer !== null) {
      window.clearTimeout(timer);
      timer = null;
    }
  };

  const scheduleNext = () => {
    clearTimer();
    if (stopped || document.visibilityState !== "visible") return;
    timer = window.setTimeout(() => {
      timer = null;
      void ping();
    }, INTERVAL_MS);
  };

  const stop = () => {
    if (stopped) return;
    stopped = true;
    clearTimer();
    controller?.abort();
    controller = null;
    document.removeEventListener("visibilitychange", handleVisibility);
    unsubscribeExpired();
  };

  const ping = async () => {
    if (stopped || inFlight || document.visibilityState !== "visible") return;
    inFlight = true;
    lastPing = Date.now();
    controller = new AbortController();
    try {
      await apiFetch<{ ok: boolean }>("/api/keepalive", { signal: controller.signal });
    } catch {
      // 401 is already broadcast via notifySessionExpired; ignore aborts & transient glitches.
    } finally {
      inFlight = false;
      controller = null;
      if (!stopped) scheduleNext();
    }
  };

  const handleVisibility = () => {
    if (stopped) return;
    if (document.visibilityState === "hidden") {
      clearTimer();
      return;
    }
    if (Date.now() - lastPing >= 45_000) {
      void ping();
    } else {
      scheduleNext();
    }
  };

  document.addEventListener("visibilitychange", handleVisibility);
  const unsubscribeExpired = onSessionExpired(stop);
  scheduleNext();

  return stop;
}

// --- Bootstrap ---

export const api = {
  bootstrap: (opts?: { signal?: AbortSignal }) =>
    apiFetch<BootstrapResponse>("/api/bootstrap", { signal: opts?.signal }),

  // Owner Setup
  getOwnerOverview: () => apiFetch<OwnerOverview>("/api/owner/overview"),
  createBin: (input: BinInput) =>
    apiFetch<Bin>("/api/owner/bins", { method: "POST", body: input }),
  updateBin: (binId: string, input: BinInput) =>
    apiFetch<Bin>(`/api/owner/bins/${encodeURIComponent(binId)}`, {
      method: "PUT",
      body: input,
    }),
  deleteBin: (binId: string) =>
    apiFetch<void>(`/api/owner/bins/${encodeURIComponent(binId)}`, { method: "DELETE" }),

  listBinTemplates: async (): Promise<BinTemplate[]> => {
    const res = await apiFetch<{ items: BinTemplate[] | null }>("/api/owner/templates");
    return res?.items ?? [];
  },
  createBinTemplate: (input: BinTemplateInput) =>
    apiFetch<BinTemplate>("/api/owner/templates", { method: "POST", body: input }),
  updateBinTemplate: (templateId: string, input: BinTemplateInput) =>
    apiFetch<BinTemplate>(`/api/owner/templates/${encodeURIComponent(templateId)}`, {
      method: "PUT",
      body: input,
    }),
  deleteBinTemplate: (templateId: string) =>
    apiFetch<void>(`/api/owner/templates/${encodeURIComponent(templateId)}`, {
      method: "DELETE",
    }),

  // Member Hub
  getMemberHub: () => apiFetch<MemberHubView>("/api/member/hub"),
  applyMemberHomeLayout: () =>
    apiFetch<HomeLayoutPushResult>("/api/member/apply-home", { method: "POST" }),
  completeMemberOnboarding: (completed: boolean) =>
    apiFetch<MemberOnboardingView>("/api/member/onboarding/complete", {
      method: "POST",
      body: { completed },
    }),

  // Bin Manager Console
  getBinOverview: (binId: string, opts?: { signal?: AbortSignal }) =>
    apiFetch<BinOverview>(`/api/bins/${encodeURIComponent(binId)}/overview`, {
      signal: opts?.signal,
    }),

  getBinLiveStatus: (binId: string, opts?: { signal?: AbortSignal }) =>
    apiFetch<BinLiveStatus>(`/api/bins/${encodeURIComponent(binId)}/live-status`, {
      signal: opts?.signal,
    }),

  getHouseholdSummary: (binId: string, opts?: { signal?: AbortSignal }) =>
    apiFetch<HouseholdSummary>(`/api/bins/${encodeURIComponent(binId)}/household-summary`, {
      signal: opts?.signal,
    }),

  executeHouseholdQuickAction: (binId: string, input: HouseholdQuickActionInput) =>
    apiFetch<HouseholdQuickActionResult>(
      `/api/bins/${encodeURIComponent(binId)}/people/quick-action`,
      { method: "POST", body: input },
    ),

  stopBinSession: (binId: string, sessionId: string, reason: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/sessions/${encodeURIComponent(sessionId)}/stop`,
      { method: "POST", body: { reason } },
    ),

  messageBinSession: (binId: string, sessionId: string, message: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/sessions/${encodeURIComponent(sessionId)}/message`,
      { method: "POST", body: { message } },
    ),

  // Sub-Bins
  createSubBin: (binId: string, input: SubBinInput) =>
    apiFetch<AccessGroup>(`/api/bins/${encodeURIComponent(binId)}/subbins`, {
      method: "POST",
      body: input,
    }),

  updateSubBin: (binId: string, groupId: string | number, input: SubBinInput) =>
    apiFetch<AccessGroup>(
      `/api/bins/${encodeURIComponent(binId)}/subbins/${encodeURIComponent(String(groupId))}`,
      { method: "PUT", body: input },
    ),

  deleteSubBin: (binId: string, groupId: string | number) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/subbins/${encodeURIComponent(String(groupId))}`,
      { method: "DELETE" },
    ),

  // Members & Profiles
  createMember: (binId: string, input: MemberCreateInput) =>
    apiFetch<AdminUser>(`/api/bins/${encodeURIComponent(binId)}/members`, {
      method: "POST",
      body: input,
    }),

  updateMember: (binId: string, userId: string | number, input: MemberUpdateInput) =>
    apiFetch<AdminUser>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}`,
      { method: "PUT", body: input },
    ),

  deleteMember: (binId: string, userId: string | number) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}`,
      { method: "DELETE" },
    ),

  listBinMemberProfiles: async (binId: string): Promise<BinMemberProfileOption[]> => {
    const res = await apiFetch<{ items: BinMemberProfileOption[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/profiles`,
    );
    return res?.items ?? [];
  },

  listMemberProfiles: async (binId: string, userId: string | number): Promise<UserProfile[]> => {
    const res = await apiFetch<{ items: UserProfile[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}/profiles`,
    );
    return res?.items ?? [];
  },

  createMemberProfile: (binId: string, userId: string | number, input: ProfileCreateInput) =>
    apiFetch<UserProfile>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}/profiles`,
      { method: "POST", body: input },
    ),

  updateMemberProfile: (
    binId: string,
    userId: string | number,
    profileId: string,
    input: ProfileUpdateInput,
  ) =>
    apiFetch<UserProfile>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}/profiles/${encodeURIComponent(profileId)}`,
      { method: "PATCH", body: input },
    ),

  deleteMemberProfile: (binId: string, userId: string | number, profileId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}/profiles/${encodeURIComponent(profileId)}`,
      { method: "DELETE" },
    ),

  // Catalog & Shared Collections
  searchBinCatalog: async (binId: string, q: string): Promise<CatalogItem[]> => {
    const params = new URLSearchParams();
    if (q.trim()) params.set("q", q.trim());
    const qs = params.toString();
    const res = await apiFetch<{ items: CatalogItem[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/catalog${qs ? `?${qs}` : ""}`,
    );
    return res?.items ?? [];
  },

  createCollection: (binId: string, input: SharedCollectionInput) =>
    apiFetch<SharedCollection>(`/api/bins/${encodeURIComponent(binId)}/collections`, {
      method: "POST",
      body: input,
    }),

  updateCollection: (binId: string, colId: string, input: SharedCollectionInput) =>
    apiFetch<SharedCollection>(
      `/api/bins/${encodeURIComponent(binId)}/collections/${encodeURIComponent(colId)}`,
      { method: "PUT", body: input },
    ),

  deleteCollection: (binId: string, colId: string, cleanupMirrors: boolean) =>
    apiFetch<CollectionDeleteResult>(
      `/api/bins/${encodeURIComponent(binId)}/collections/${encodeURIComponent(colId)}?cleanup_mirrors=${cleanupMirrors ? "true" : "false"}`,
      { method: "DELETE" },
    ),

  syncCollection: (binId: string, colId: string) =>
    apiFetch<SharedCollection>(
      `/api/bins/${encodeURIComponent(binId)}/collections/${encodeURIComponent(colId)}/sync`,
      { method: "POST" },
    ),

  listSourceCollections: async (binId: string): Promise<SourceCollectionItem[]> => {
    const res = await apiFetch<{ items: SourceCollectionItem[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/source-collections`,
    );
    return res?.items ?? [];
  },

  shareSourceCollection: (binId: string, input: SourceCollectionShareInput) =>
    apiFetch<SourceCollectionItem>(
      `/api/bins/${encodeURIComponent(binId)}/source-collections/share`,
      { method: "PUT", body: input },
    ),

  // Default Home Layout
  getHomeLayout: (binId: string) =>
    apiFetch<HomeLayoutView>(`/api/bins/${encodeURIComponent(binId)}/home-layout`),

  saveHomeLayout: (binId: string, input: HomeLayoutSaveInput) =>
    apiFetch<Bin>(`/api/bins/${encodeURIComponent(binId)}/home-layout`, {
      method: "PUT",
      body: input,
    }),

  pushHomeLayout: (binId: string, userId?: number) =>
    apiFetch<HomeLayoutPushResult>(`/api/bins/${encodeURIComponent(binId)}/home-layout/push`, {
      method: "POST",
      body: userId ? { user_id: userId } : {},
    }),

  upsertScopedHomeLayout: (binId: string, input: ScopedHomeLayoutUpsertInput) =>
    apiFetch<HomeLayoutView>(
      `/api/bins/${encodeURIComponent(binId)}/home-layout/scopes`,
      { method: "PUT", body: input },
    ),

  deleteScopedHomeLayout: (binId: string, scopeId: string) =>
    apiFetch<HomeLayoutView>(
      `/api/bins/${encodeURIComponent(binId)}/home-layout/scopes/${encodeURIComponent(scopeId)}`,
      { method: "DELETE" },
    ),

  pushScopedHomeLayout: (binId: string, scopeId: string) =>
    apiFetch<HomeLayoutPushResult>(
      `/api/bins/${encodeURIComponent(binId)}/home-layout/scopes/${encodeURIComponent(scopeId)}/push`,
      { method: "POST", body: {} },
    ),

  // Invites, Invite Codes & Requests
  getBinInvitesAndRequests: (binId: string) =>
    apiFetch<BinInvitesView>(`/api/bins/${encodeURIComponent(binId)}/invites-and-requests`),

  createBinInvite: (binId: string, input: BinInviteCreateInput) =>
    apiFetch<InvitationDelivery>(`/api/bins/${encodeURIComponent(binId)}/invites`, {
      method: "POST",
      body: input,
    }),

  revokeBinInvite: (binId: string, inviteId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/invites/${encodeURIComponent(inviteId)}`,
      { method: "DELETE" },
    ),

  createBinInviteCode: (binId: string, input: BinInviteCodeCreateInput) =>
    apiFetch<InviteCode>(`/api/bins/${encodeURIComponent(binId)}/invite-codes`, {
      method: "POST",
      body: input,
    }),

  topUpBinInviteCode: (binId: string, codeId: string, additionalUses: number) =>
    apiFetch<InviteCode>(
      `/api/bins/${encodeURIComponent(binId)}/invite-codes/${encodeURIComponent(codeId)}/top-up`,
      { method: "POST", body: { additional_uses: additionalUses } },
    ),

  updateBinInviteCode: (
    binId: string,
    codeId: string,
    input: BinInviteCodeUpdateInput,
  ) =>
    apiFetch<InviteCode>(
      `/api/bins/${encodeURIComponent(binId)}/invite-codes/${encodeURIComponent(codeId)}`,
      { method: "PUT", body: input },
    ),

  deleteBinInviteCode: (binId: string, codeId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/invite-codes/${encodeURIComponent(codeId)}`,
      { method: "DELETE" },
    ),

  approveBinRequest: (binId: string, requestId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/requests/${encodeURIComponent(requestId)}/approve`,
      { method: "POST", body: {} },
    ),

  declineBinRequest: (binId: string, requestId: string, reason: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/requests/${encodeURIComponent(requestId)}/decline`,
      { method: "POST", body: { reason } },
    ),

  // Time Controls
  getBinTimeControls: (binId: string) =>
    apiFetch<BinTimeControlsView>(`/api/bins/${encodeURIComponent(binId)}/time-controls`),

  createTimeRule: (binId: string, input: TimeRuleInput) =>
    apiFetch<TimeRuleStatus>(`/api/bins/${encodeURIComponent(binId)}/time-controls`, {
      method: "POST",
      body: input,
    }),

  updateTimeRule: (binId: string, ruleId: string, input: TimeRuleInput) =>
    apiFetch<TimeRuleStatus>(
      `/api/bins/${encodeURIComponent(binId)}/time-controls/${encodeURIComponent(ruleId)}`,
      { method: "PUT", body: input },
    ),

  deleteTimeRule: (binId: string, ruleId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/time-controls/${encodeURIComponent(ruleId)}`,
      { method: "DELETE" },
    ),

  grantTimeRuleBonus: (
    binId: string,
    ruleId: string,
    minutes: number,
    reset = false,
    note = "",
  ) =>
    apiFetch<TimeRuleStatus>(
      `/api/bins/${encodeURIComponent(binId)}/time-controls/${encodeURIComponent(ruleId)}/bonus`,
      { method: "POST", body: reset ? { reset: true, note } : { minutes, note } },
    ),

  getTimeRuleLog: (binId: string, ruleId: string) =>
    apiFetch<TimeRuleLogView>(
      `/api/bins/${encodeURIComponent(binId)}/time-controls/${encodeURIComponent(ruleId)}/log`,
    ),

  freezeTimeRule: (
    binId: string,
    ruleId: string,
    durationMinutes: number,
    reason: string,
  ) =>
    apiFetch<TimeRuleStatus>(
      `/api/bins/${encodeURIComponent(binId)}/time-controls/${encodeURIComponent(ruleId)}/freeze`,
      { method: "POST", body: { duration_minutes: durationMinutes, reason } },
    ),

  enforceBinTimeControlsNow: (binId: string) =>
    apiFetch<TimeControlsEnforceResult>(
      `/api/bins/${encodeURIComponent(binId)}/time-controls/enforce-now`,
      { method: "POST", body: {} },
    ),

  // Activity & Watch-Time Insights
  getBinInsights: (binId: string, range: InsightsRange = "7d") =>
    apiFetch<BinInsightsView>(
      `/api/bins/${encodeURIComponent(binId)}/insights?range=${encodeURIComponent(range)}`,
    ),

  // Broadcast Messaging
  broadcastBinMessage: (binId: string, input: BinBroadcastInput) =>
    apiFetch<BinBroadcastResult>(
      `/api/bins/${encodeURIComponent(binId)}/broadcast`,
      { method: "POST", body: input },
    ),

  // Lifecycle Policies & Member Guest Expiry
  updateBinLifecyclePolicy: (binId: string, input: BinLifecyclePolicyInput) =>
    apiFetch<BinLifecyclePolicyResult>(
      `/api/bins/${encodeURIComponent(binId)}/lifecycle`,
      { method: "PUT", body: input },
    ),

  sweepBinLifecycle: (binId: string) =>
    apiFetch<LifecycleSweepResult>(
      `/api/bins/${encodeURIComponent(binId)}/lifecycle/sweep`,
      { method: "POST", body: {} },
    ),

  updateMemberLifecycle: (
    binId: string,
    userId: string | number,
    input: MemberLifecycleInput,
  ) =>
    apiFetch<BinMemberView>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}/lifecycle`,
      { method: "PUT", body: input },
    ),

  listMemberLoginSessions: (binId: string, userId: string | number) =>
    apiFetch<MemberLoginSessionsView>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}/sessions`,
    ),

  revokeMemberLoginSession: (
    binId: string,
    userId: string | number,
    sessionId: string,
  ) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}/sessions/${encodeURIComponent(sessionId)}`,
      { method: "DELETE" },
    ),

  signOutMemberAllDevices: (binId: string, userId: string | number) =>
    apiFetch<MemberSignOutResult>(
      `/api/bins/${encodeURIComponent(binId)}/members/${encodeURIComponent(String(userId))}/sign-out-all`,
      { method: "POST", body: {} },
    ),

  // Bin Libraries & Generic Timed Passes
  listBinLibraries: async (binId: string): Promise<BinLibrary[]> => {
    const res = await apiFetch<{ items: BinLibrary[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/libraries`,
    );
    return res?.items ?? [];
  },

  listBinTimedPasses: async (binId: string): Promise<TimedPassView[]> => {
    const res = await apiFetch<{ items: TimedPassView[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/passes`,
    );
    return res?.items ?? [];
  },

  createBinTimedPass: (binId: string, input: TimedPassCreateInput) =>
    apiFetch<TimedPassView>(`/api/bins/${encodeURIComponent(binId)}/passes`, {
      method: "POST",
      body: input,
    }),

  revokeBinTimedPass: (binId: string, passId: string) =>
    apiFetch<TimedPassView>(
      `/api/bins/${encodeURIComponent(binId)}/passes/${encodeURIComponent(passId)}`,
      { method: "DELETE" },
    ),

  // Instant QR Guest Pass
  createGuestPass: (binId: string, input: GuestPassCreateInput) =>
    apiFetch<GuestPassResult>(`/api/bins/${encodeURIComponent(binId)}/guest-pass`, {
      method: "POST",
      body: input,
    }),

  // Per-Bin Multi-Destination Webhooks & Weekly Digest
  getBinWebhooks: (binId: string) =>
    apiFetch<BinWebhooksView>(`/api/bins/${encodeURIComponent(binId)}/webhooks`),

  createWebhookDestination: (binId: string, input: WebhookDestinationInput) =>
    apiFetch<WebhookDestinationMutationResult>(
      `/api/bins/${encodeURIComponent(binId)}/webhooks/destinations`,
      { method: "POST", body: input },
    ),

  updateWebhookDestination: (
    binId: string,
    destId: string,
    input: WebhookDestinationInput,
  ) =>
    apiFetch<WebhookDestinationMutationResult>(
      `/api/bins/${encodeURIComponent(binId)}/webhooks/destinations/${encodeURIComponent(destId)}`,
      { method: "PUT", body: input },
    ),

  deleteWebhookDestination: (binId: string, destId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/webhooks/destinations/${encodeURIComponent(destId)}`,
      { method: "DELETE" },
    ),

  testWebhookDestination: (binId: string, destId: string) =>
    apiFetch<WebhookTestResult>(
      `/api/bins/${encodeURIComponent(binId)}/webhooks/destinations/${encodeURIComponent(destId)}/test`,
      { method: "POST", body: {} },
    ),

  sendWebhookDestinationDigest: (binId: string, destId: string) =>
    apiFetch<WeeklyDigestSendResult>(
      `/api/bins/${encodeURIComponent(binId)}/webhooks/destinations/${encodeURIComponent(destId)}/digest/send`,
      { method: "POST", body: {} },
    ),

  rotateWebhookDestinationSecret: (binId: string, destId: string) =>
    apiFetch<WebhookDestinationMutationResult>(
      `/api/bins/${encodeURIComponent(binId)}/webhooks/destinations/${encodeURIComponent(destId)}/rotate-secret`,
      { method: "POST", body: {} },
    ),

  // Full Member Activity Log
  getBinActivity: (binId: string, query: BinActivityQuery = {}) => {
    const params = new URLSearchParams();
    if (query.range) params.set("range", query.range);
    if (query.user_id && query.user_id > 0) params.set("user_id", String(query.user_id));
    if (query.profile_name && query.profile_name.trim()) {
      params.set("profile_name", query.profile_name.trim());
    }
    if (query.method) params.set("method", query.method);
    if (query.location) params.set("location", query.location);
    if (query.outcome) params.set("outcome", query.outcome);
    if (query.q && query.q.trim()) params.set("q", query.q.trim());
    if (query.limit && query.limit > 0) params.set("limit", String(query.limit));
    const qs = params.toString();
    return apiFetch<BinActivityView>(
      `/api/bins/${encodeURIComponent(binId)}/activity${qs ? `?${qs}` : ""}`,
    );
  },

  // Onboarding Guide (#7)
  getBinOnboarding: (binId: string) =>
    apiFetch<BinOnboardingConfig>(`/api/bins/${encodeURIComponent(binId)}/onboarding`),

  updateBinOnboarding: (binId: string, config: BinOnboardingConfig) =>
    apiFetch<BinOnboardingConfig>(`/api/bins/${encodeURIComponent(binId)}/onboarding`, {
      method: "PUT",
      body: config,
    }),

  updateSubBinOnboarding: (binId: string, subGroupId: string | number, config: BinOnboardingConfig) =>
    apiFetch<BinOnboardingConfig>(
      `/api/bins/${encodeURIComponent(binId)}/onboarding/subbins/${encodeURIComponent(String(subGroupId))}`,
      { method: "PUT", body: config },
    ),

  deleteSubBinOnboarding: (binId: string, subGroupId: string | number) =>
    apiFetch<BinOnboardingConfig>(
      `/api/bins/${encodeURIComponent(binId)}/onboarding/subbins/${encodeURIComponent(String(subGroupId))}`,
      { method: "DELETE" },
    ),

  // Scheduled Home Screens (#8)
  createScheduledHomeLayout: (binId: string, input: ScheduledHomeLayoutInput) =>
    apiFetch<ScheduledHomeLayout>(
      `/api/bins/${encodeURIComponent(binId)}/home-layout/schedules`,
      { method: "POST", body: input },
    ),

  updateScheduledHomeLayout: (
    binId: string,
    scheduleId: string,
    input: ScheduledHomeLayoutInput,
  ) =>
    apiFetch<ScheduledHomeLayout>(
      `/api/bins/${encodeURIComponent(binId)}/home-layout/schedules/${encodeURIComponent(scheduleId)}`,
      { method: "PUT", body: input },
    ),

  deleteScheduledHomeLayout: (binId: string, scheduleId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/home-layout/schedules/${encodeURIComponent(scheduleId)}`,
      { method: "DELETE" },
    ),

  activateScheduledHomeLayout: (binId: string, scheduleId: string) =>
    apiFetch<HomeLayoutView>(
      `/api/bins/${encodeURIComponent(binId)}/home-layout/schedules/${encodeURIComponent(scheduleId)}/activate`,
      { method: "POST", body: {} },
    ),

  restoreDefaultHomeLayout: (binId: string) =>
    apiFetch<HomeLayoutView>(
      `/api/bins/${encodeURIComponent(binId)}/home-layout/schedules/restore-default`,
      { method: "POST", body: {} },
    ),

  // Request Auto-Moderation Rules (#9)
  listRequestAutoRules: async (binId: string): Promise<RequestAutoRule[]> => {
    const res = await apiFetch<{ items: RequestAutoRule[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/request-rules`,
    );
    return res?.items ?? [];
  },

  createRequestAutoRule: (binId: string, input: RequestAutoRuleInput) =>
    apiFetch<RequestAutoRule>(`/api/bins/${encodeURIComponent(binId)}/request-rules`, {
      method: "POST",
      body: input,
    }),

  updateRequestAutoRule: (binId: string, ruleId: string, input: RequestAutoRuleInput) =>
    apiFetch<RequestAutoRule>(
      `/api/bins/${encodeURIComponent(binId)}/request-rules/${encodeURIComponent(ruleId)}`,
      { method: "PUT", body: input },
    ),

  deleteRequestAutoRule: (binId: string, ruleId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/request-rules/${encodeURIComponent(ruleId)}`,
      { method: "DELETE" },
    ),

  runRequestAutoRulesNow: (binId: string) =>
    apiFetch<RequestAutoEvalResult>(
      `/api/bins/${encodeURIComponent(binId)}/request-rules/run-now`,
      { method: "POST", body: {} },
    ),

  previewRequestAutoRules: (binId: string) =>
    apiFetch<RequestAutoPreviewResult>(
      `/api/bins/${encodeURIComponent(binId)}/request-rules/preview`,
      { method: "POST", body: {} },
    ),

  // Owner Cross-Bin Request Demand Radar
  approveCrossBinDemand: (requestIds: string[]) =>
    apiFetch<CrossBinDemandApproveResult>("/api/owner/demand-radar/approve", {
      method: "POST",
      body: { request_ids: requestIds },
    }),

  // Co-Manager Scoped Permissions (Manager vs. Helper)
  addBinManager: (binId: string, userId: number, role: ManagerRole) =>
    apiFetch<Bin>(`/api/bins/${encodeURIComponent(binId)}/managers`, {
      method: "POST",
      body: { user_id: userId, role },
    }),

  removeBinManager: (binId: string, userId: number) =>
    apiFetch<Bin>(
      `/api/bins/${encodeURIComponent(binId)}/managers/${encodeURIComponent(String(userId))}`,
      { method: "DELETE" },
    ),

  updateBinManagerRole: (binId: string, userId: number, role: ManagerRole) =>
    apiFetch<Bin>(
      `/api/bins/${encodeURIComponent(binId)}/managers/${encodeURIComponent(String(userId))}/role`,
      { method: "PUT", body: { role } },
    ),

  // Friendly Device Nicknames & New-Device Alerts
  listBinDevices: (binId: string) =>
    apiFetch<BinDevicesView>(`/api/bins/${encodeURIComponent(binId)}/devices`),

  updateBinDeviceAlertSettings: (binId: string, input: BinDeviceAlertSettingsInput) =>
    apiFetch<BinDevicesView>(`/api/bins/${encodeURIComponent(binId)}/devices/settings`, {
      method: "PUT",
      body: input,
    }),

  updateBinDevice: (binId: string, deviceKey: string, input: BinDeviceUpdateInput) =>
    apiFetch<BinDeviceRecord>(
      `/api/bins/${encodeURIComponent(binId)}/devices/${encodeURIComponent(deviceKey)}`,
      { method: "PUT", body: input },
    ),

  deleteBinDevice: (binId: string, deviceKey: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/devices/${encodeURIComponent(deviceKey)}`,
      { method: "DELETE" },
    ),

  // Screen-Time Bank & Rewards
  getBinTimeBank: (binId: string) =>
    apiFetch<BinTimeBankView>(`/api/bins/${encodeURIComponent(binId)}/time-bank`),

  updateBinTimeBankConfig: (binId: string, input: ScreenTimeBankConfig) =>
    apiFetch<BinTimeBankView>(`/api/bins/${encodeURIComponent(binId)}/time-bank/config`, {
      method: "PUT",
      body: input,
    }),

  adjustBinTimeBank: (binId: string, input: TimeBankAdjustInput) =>
    apiFetch<BinTimeBankView>(`/api/bins/${encodeURIComponent(binId)}/time-bank/adjust`, {
      method: "POST",
      body: input,
    }),

  redeemMyBinTimeBank: (input: TimeBankRedeemInput) =>
    apiFetch<MemberHubView>("/api/my-bin/time-bank/redeem", {
      method: "POST",
      body: input,
    }),

  // "Ask Manager" Self-Service Requests (My Bin + Manager Inbox)
  searchMyBinCatalogForPass: async (query: string, limit = 16): Promise<CatalogItem[]> => {
    const params = new URLSearchParams({ limit: String(limit) });
    if (query.trim()) params.set("q", query.trim());
    const res = await apiFetch<{ items: CatalogItem[] | null }>(
      `/api/my-bin/catalog?${params.toString()}`,
    );
    return res?.items ?? [];
  },

  createMyBinAsk: (input: MemberAskCreateInput) =>
    apiFetch<MemberAsk>("/api/my-bin/asks", { method: "POST", body: input }),

  cancelMyBinAsk: (askId: string) =>
    apiFetch<void>(`/api/my-bin/asks/${encodeURIComponent(askId)}`, { method: "DELETE" }),

  listBinMemberAsks: async (binId: string): Promise<MemberAsk[]> => {
    const res = await apiFetch<{ items: MemberAsk[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/asks`,
    );
    return res?.items ?? [];
  },

  approveBinMemberAsk: (binId: string, askId: string, input: MemberAskResolveInput = {}) =>
    apiFetch<MemberAsk>(
      `/api/bins/${encodeURIComponent(binId)}/asks/${encodeURIComponent(askId)}/approve`,
      { method: "POST", body: input },
    ),

  declineBinMemberAsk: (binId: string, askId: string, input: MemberAskResolveInput = {}) =>
    apiFetch<MemberAsk>(
      `/api/bins/${encodeURIComponent(binId)}/asks/${encodeURIComponent(askId)}/decline`,
      { method: "POST", body: input },
    ),

  // --- HH-02: Simple Family Routines ---
  listFamilyRoutines: async (binId: string): Promise<FamilyRoutine[]> => {
    const res = await apiFetch<{ items: FamilyRoutine[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/routines`,
    );
    return res?.items ?? [];
  },

  createFamilyRoutine: (binId: string, input: FamilyRoutineInput) =>
    apiFetch<FamilyRoutine>(`/api/bins/${encodeURIComponent(binId)}/routines`, {
      method: "POST",
      body: input,
    }),

  updateFamilyRoutine: (binId: string, routineId: string, input: FamilyRoutineInput) =>
    apiFetch<FamilyRoutine>(
      `/api/bins/${encodeURIComponent(binId)}/routines/${encodeURIComponent(routineId)}`,
      { method: "PUT", body: input },
    ),

  deleteFamilyRoutine: (binId: string, routineId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/routines/${encodeURIComponent(routineId)}`,
      { method: "DELETE" },
    ),

  previewFamilyRoutine: (
    binId: string,
    input: FamilyRoutinePreviewInput,
    options?: { signal?: AbortSignal },
  ) =>
    apiFetch<FamilyRoutinePreviewResult>(
      `/api/bins/${encodeURIComponent(binId)}/routines/preview`,
      { method: "POST", body: input, signal: options?.signal },
    ),

  // --- HH-04: Unified Household Approval Inbox & In-App Notifications ---
  getBinInbox: (
    binId: string,
    params?: { type?: "all" | "asks" | "media"; status?: "all" | "pending" | "resolved" },
    options?: { signal?: AbortSignal },
  ) => {
    const qs = new URLSearchParams();
    if (params?.type && params.type !== "all") qs.set("type", params.type);
    if (params?.status && params.status !== "all") qs.set("status", params.status);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return apiFetch<HouseholdInboxView>(
      `/api/bins/${encodeURIComponent(binId)}/inbox${suffix}`,
      { signal: options?.signal },
    );
  },

  listMyNotifications: (
    params?: { binId?: string; unreadOnly?: boolean },
    options?: { signal?: AbortSignal },
  ) => {
    const qs = new URLSearchParams();
    if (params?.binId) qs.set("bin_id", params.binId);
    if (params?.unreadOnly) qs.set("unread_only", "true");
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return apiFetch<NotificationFeedView>(`/api/notifications${suffix}`, {
      signal: options?.signal,
    });
  },

  markNotificationRead: (notifId: string) =>
    apiFetch<void>(`/api/notifications/${encodeURIComponent(notifId)}/read`, {
      method: "POST",
      body: {},
    }),

  markAllNotificationsRead: (binId?: string) =>
    apiFetch<{ marked_read: number }>("/api/notifications/read-all", {
      method: "POST",
      body: binId ? { bin_id: binId } : {},
    }),

  getNotificationPreferences: () =>
    apiFetch<NotificationPreferences>("/api/notifications/preferences"),

  updateNotificationPreferences: (prefs: NotificationPreferences) =>
    apiFetch<NotificationPreferences>("/api/notifications/preferences", {
      method: "PUT",
      body: prefs,
    }),

  // --- HH-13: Resumable Family Setup & Safe Helper Invites ---
  getBinSetupChecklist: (binId: string, options?: { signal?: AbortSignal }) =>
    apiFetch<BinSetupChecklistView>(
      `/api/bins/${encodeURIComponent(binId)}/setup-checklist`,
      { signal: options?.signal },
    ),

  updateBinSetupChecklist: (binId: string, input: BinSetupChecklistUpdateInput) =>
    apiFetch<BinSetupChecklistView>(
      `/api/bins/${encodeURIComponent(binId)}/setup-checklist`,
      { method: "PUT", body: input },
    ),

  completeHelperInvite: (binId: string, inviteId: string, userId?: number) =>
    apiFetch<CompleteHelperInviteResult>(
      `/api/bins/${encodeURIComponent(binId)}/invites/${encodeURIComponent(inviteId)}/complete-helper`,
      { method: "POST", body: userId ? { user_id: userId } : {} },
    ),

  // --- HH-14: Simplified Sectioned My Bin Endpoints ---
  getMyBinStatus: (options?: { signal?: AbortSignal }) =>
    apiFetch<MyBinStatusView>("/api/my-bin/status", { signal: options?.signal }),

  getMyBinLibrary: (options?: { signal?: AbortSignal }) =>
    apiFetch<MyBinLibraryView>("/api/my-bin/library", { signal: options?.signal }),

  // --- HH-05: Media-Request Progress, Follow Subscriptions & Playable Readiness ---
  getMyBinRequests: (options?: { signal?: AbortSignal }) =>
    apiFetch<MyBinRequestsView>("/api/my-bin/requests", { signal: options?.signal }),

  followMyBinRequest: (input: FollowRequestInput) =>
    apiFetch<RequestSubscription>("/api/my-bin/requests/follow", {
      method: "POST",
      body: input,
    }),

  unfollowMyBinRequest: (subId: string) =>
    apiFetch<void>(`/api/my-bin/requests/follow/${encodeURIComponent(subId)}`, {
      method: "DELETE",
    }),

  // --- HH-06: Member-Safe My Devices & Active-Playback View ---
  getMyBinDevices: (
    params?: { limit?: number; offset?: number },
    options?: { signal?: AbortSignal },
  ) => {
    const qs = new URLSearchParams();
    if (params?.limit) qs.set("limit", String(params.limit));
    if (params?.offset) qs.set("offset", String(params.offset));
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return apiFetch<MemberDevicesView>(`/api/my-bin/devices${suffix}`, {
      signal: options?.signal,
    });
  },

  stopMyPlaybackSession: (sessionId: string) =>
    apiFetch<MemberStopPlaybackResult>("/api/my-bin/devices/stop-playback", {
      method: "POST",
      body: { session_id: sessionId },
    }),

  signOutMyDevice: (input: MemberSignOutInput) =>
    apiFetch<MemberSignOutSelfResult>("/api/my-bin/devices/sign-out", {
      method: "POST",
      body: input,
    }),

  forgetMyDeviceNickname: (deviceKey: string) =>
    apiFetch<MemberDeviceNicknameResult>(
      `/api/my-bin/devices/${encodeURIComponent(deviceKey)}/nickname`,
      { method: "DELETE" },
    ),

  renameMyDeviceNickname: (deviceKey: string, nickname: string) =>
    apiFetch<MemberDeviceNicknameResult>(
      `/api/my-bin/devices/${encodeURIComponent(deviceKey)}/nickname`,
      { method: "PUT", body: { nickname } },
    ),

  getTitleUnlockRecovery: () => apiFetch<TitleUnlockRecovery>("/api/owner/title-unlock-recovery"),
  retryTitleUnlockCleanup: (passId: string) =>
    apiFetch<TimedPassView>(
      `/api/owner/title-unlock-recovery/${encodeURIComponent(passId)}/retry`,
      { method: "POST", body: {} },
    ),

  // --- HH-15: Person-Focused Temporary Access Preview & Rollback Retry ---
  previewBinTimedPass: (
    binId: string,
    input: TimedPassCreateInput,
    options?: { signal?: AbortSignal },
  ) =>
    apiFetch<TimedPassPreview>(
      `/api/bins/${encodeURIComponent(binId)}/timed-passes/preview`,
      { method: "POST", body: input, signal: options?.signal },
    ),

  retryTimedPassRevert: (binId: string, passId: string) =>
    apiFetch<TimedPassView>(
      `/api/bins/${encodeURIComponent(binId)}/timed-passes/${encodeURIComponent(passId)}/retry-revert`,
      { method: "POST", body: {} },
    ),

  // --- HH-16: Connected Family Shelves & Permission-Filtered Home Screen Preview ---
  previewFamilyShelf: (
    binId: string,
    input: FamilyShelfPreviewInput,
    options?: { signal?: AbortSignal },
  ) =>
    apiFetch<FamilyShelfPreview>(
      `/api/bins/${encodeURIComponent(binId)}/shelves/preview`,
      { method: "POST", body: input, signal: options?.signal },
    ),

  shareFamilyShelf: (binId: string, input: FamilyShelfShareInput) =>
    apiFetch<FamilyShelfShareResult>(
      `/api/bins/${encodeURIComponent(binId)}/shelves/share`,
      { method: "POST", body: input },
    ),

  // --- HH-17: Operational Household Activity Feed & Safe Compensating Actions ---
  getBinActivityFeed: (
    binId: string,
    params?: { limit?: number; cursor?: string },
    options?: { signal?: AbortSignal },
  ) => {
    const qs = new URLSearchParams();
    if (params?.limit) qs.set("limit", String(params.limit));
    if (params?.cursor) qs.set("cursor", params.cursor);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return apiFetch<HouseholdActivityFeedView>(
      `/api/bins/${encodeURIComponent(binId)}/activity-feed${suffix}`,
      { signal: options?.signal },
    );
  },

  undoBinActivityEvent: (
    binId: string,
    eventId: string,
    expectedOperationId?: string,
  ) =>
    apiFetch<HouseholdActivityUndoResult>(
      `/api/bins/${encodeURIComponent(binId)}/activity-feed/${encodeURIComponent(eventId)}/undo`,
      {
        method: "POST",
        body: expectedOperationId ? { expected_operation_id: expectedOperationId } : {},
      },
    ),

  // --- HH-18: Owner Service Health & Scheduled Maintenance Notices ---
  getOwnerHealth: () => apiFetch<ServiceHealthSummary>("/api/owner/health"),

  // --- Issue #1: Silo API Key Scope Detection & On-Demand Refresh ---
  getOwnerScopes: () => apiFetch<ServerCapabilities>("/api/owner/scopes"),

  refreshOwnerScopes: () =>
    apiFetch<ServerCapabilities>("/api/owner/scopes/refresh", {
      method: "POST",
      body: {},
    }),

  listOwnerMaintenanceNotices: async (): Promise<MaintenanceNoticeView[]> => {
    const res = await apiFetch<{ items: MaintenanceNoticeView[] | null }>(
      "/api/owner/maintenance-notices",
    );
    return res?.items ?? [];
  },

  createMaintenanceNotice: (input: MaintenanceNoticeInput) =>
    apiFetch<MaintenanceNoticeView>("/api/owner/maintenance-notices", {
      method: "POST",
      body: input,
    }),

  updateMaintenanceNotice: (noticeId: string, input: MaintenanceNoticeInput) =>
    apiFetch<MaintenanceNoticeView>(
      `/api/owner/maintenance-notices/${encodeURIComponent(noticeId)}`,
      { method: "PUT", body: input },
    ),

  cancelMaintenanceNotice: (noticeId: string) =>
    apiFetch<MaintenanceNoticeView>(
      `/api/owner/maintenance-notices/${encodeURIComponent(noticeId)}`,
      { method: "DELETE" },
    ),

  getBinServiceStatus: (binId: string) =>
    apiFetch<HouseholdServiceStatus>(
      `/api/bins/${encodeURIComponent(binId)}/service-status`,
    ),

  // --- HH-19: Holiday & One-Day Routine Exceptions ---
  listRoutineExceptions: async (binId: string): Promise<RoutineExceptionView[]> => {
    const res = await apiFetch<{ items: RoutineExceptionView[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/routine-exceptions`,
    );
    return res?.items ?? [];
  },

  createRoutineException: (binId: string, input: RoutineExceptionInput) =>
    apiFetch<RoutineExceptionView>(
      `/api/bins/${encodeURIComponent(binId)}/routine-exceptions`,
      { method: "POST", body: input },
    ),

  cancelRoutineException: (binId: string, excId: string) =>
    apiFetch<void>(
      `/api/bins/${encodeURIComponent(binId)}/routine-exceptions/${encodeURIComponent(excId)}`,
      { method: "DELETE" },
    ),

  // --- HH-20: Playback Help & Redacted Diagnostic Summary ---
  diagnoseMyBinPlaybackHelp: (input?: { device_label?: string; title_label?: string }) =>
    apiFetch<PlaybackHelpDiagnosis>("/api/my-bin/help/diagnose", {
      method: "POST",
      body: input ?? {},
    }),

  submitMyBinSupportReport: (input: SupportReportSubmitInput) =>
    apiFetch<SupportReportSubmitResult>("/api/my-bin/help/report", {
      method: "POST",
      body: input,
    }),

  listOwnerSupportReports: async (): Promise<SupportReport[]> => {
    const res = await apiFetch<{ items: SupportReport[] | null }>(
      "/api/owner/support-reports",
    );
    return res?.items ?? [];
  },

  listBinSupportReports: async (binId: string): Promise<SupportReport[]> => {
    const res = await apiFetch<{ items: SupportReport[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/support-reports`,
    );
    return res?.items ?? [];
  },

  // --- HH-03 & HH-09: Finish Current Item & Movie Night Exceptions ---
  createFinishCurrentItemException: (
    binId: string,
    input: FinishCurrentItemCreateInput,
  ) =>
    apiFetch<FinishCurrentItemException>(
      `/api/bins/${encodeURIComponent(binId)}/exceptions/finish-item`,
      { method: "POST", body: input },
    ),

  revokeFinishCurrentItemException: (binId: string, excId: string) =>
    apiFetch<FinishCurrentItemException>(
      `/api/bins/${encodeURIComponent(binId)}/exceptions/${encodeURIComponent(excId)}`,
      { method: "DELETE" },
    ),

  listMovieNights: async (binId: string): Promise<MovieNightEvent[]> => {
    const res = await apiFetch<{ items: MovieNightEvent[] | null }>(
      `/api/bins/${encodeURIComponent(binId)}/movie-nights`,
    );
    return res?.items ?? [];
  },

  previewMovieNight: (binId: string, input: MovieNightPreviewInput) =>
    apiFetch<MovieNightPreviewResult>(
      `/api/bins/${encodeURIComponent(binId)}/movie-nights/preview`,
      { method: "POST", body: input },
    ),

  createMovieNight: (binId: string, input: MovieNightCreateInput) =>
    apiFetch<MovieNightEvent>(
      `/api/bins/${encodeURIComponent(binId)}/movie-nights`,
      { method: "POST", body: input },
    ),

  cancelMovieNight: (binId: string, eventId: string) =>
    apiFetch<MovieNightEvent>(
      `/api/bins/${encodeURIComponent(binId)}/movie-nights/${encodeURIComponent(eventId)}`,
      { method: "DELETE" },
    ),

  // --- Server-Wide Variable Terminology Engine ---
  getOwnerTerminology: () => apiFetch<OwnerTerminologyResponse>("/api/owner/terminology"),

  updateOwnerTerminology: (input: TerminologyUpdateInput) =>
    apiFetch<OwnerTerminologyResponse>("/api/owner/terminology", {
      method: "PUT",
      body: input,
    }),
};
