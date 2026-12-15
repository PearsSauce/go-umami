// 统一控制台 API 客户端：遵循 200 业务本体直出与 {code, message, request_id} 错误形状（规范 §7.3）。

export interface ApiErrorBody {
  code: string;
  message: string;
  request_id?: string;
}

export type SystemRole = "admin" | "user" | "view-only";

export interface UserProfile {
  id: string;
  username: string;
  role: SystemRole;
  disabled: boolean;
  created_at: string;
  updated_at: string;
}

export interface LoginResponse {
  access_token: string;
  refresh_token: string;
  session_no: string;
  principal_id: string;
  username?: string;
  role?: SystemRole;
  expires_at: string;
}

export interface WebsiteItem {
  ID: string;
  UserID?: string;
  TeamID?: string | null;
  Name: string;
  Domain: string;
  ShareID: string;
  ReportTimezone: string;
  ResetAt?: string | null;
}

export type TeamRole = "team-owner" | "team-manager" | "team-member" | "team-view-only";

export interface TeamMembershipView {
  id: string;
  name: string;
  role: TeamRole;
  access_code?: string;
  created_at: string;
}

export interface TeamMemberDetail {
  id: string;
  team_id: string;
  user_id: string;
  username: string;
  role: TeamRole;
  created_at: string;
}

export type ReportStepType = "path" | "event";

export interface FunnelStepInput {
  type: ReportStepType;
  value: string;
}

export interface FunnelStepResult {
  step: number;
  type: ReportStepType;
  value: string;
  visitors: number;
  dropoff: number;
  step_conversion_rate: number;
  overall_conversion_rate: number;
}

export interface FunnelResponse {
  website_id: string;
  window_minutes: number;
  steps: FunnelStepResult[];
}

export interface RetentionCell {
  day_offset: number;
  visitors: number;
  rate: number;
}

export interface RetentionRow {
  date: string;
  cohort_size: number;
  retention: RetentionCell[];
}

export interface RetentionResponse {
  website_id: string;
  timezone: string;
  route_used: "site_tz_bitmap" | "utc_hourly_splice" | "hypercore_exact";
  max_days: number;
  rows: RetentionRow[];
}

export interface AttributionItem {
  channel: string;
  conversions: number;
  share: number;
}

export interface AttributionResponse {
  website_id: string;
  model: "first_touch" | "last_touch";
  channel: "referrer_domain" | "utm_source";
  goal_type: ReportStepType;
  goal_value: string;
  lookback_days: number;
  total_conversions: number;
  items: AttributionItem[];
}

export interface GoalSpecInput {
  name?: string;
  type: ReportStepType;
  value: string;
}

export interface GoalMetricItem {
  name: string;
  type: ReportStepType;
  value: string;
  completions: number;
  visitors: number;
  conversion_rate: number;
}

export interface GoalsResponse {
  website_id: string;
  total_visitors: number;
  goals: GoalMetricItem[];
}

export interface JourneyPathItem {
  steps: string[];
  visits: number;
  visitors: number;
  share_rate: number;
}

export interface JourneyTransitionItem {
  step_index: number;
  from: string;
  to: string;
  visits: number;
  visitors: number;
}

export interface JourneyResponse {
  website_id: string;
  steps: number;
  start_path?: string;
  end_path?: string;
  total_visits: number;
  paths: JourneyPathItem[];
  transitions: JourneyTransitionItem[];
}

export interface EventDataPropertySummary {
  event_name: string;
  property_key: string;
  total: number;
  unique_values: number;
  visitors: number;
}

export interface EventDataRow {
  event_name: string;
  property_key: string;
  property_value: string;
  total: number;
  visitors: number;
}

export interface EventDataResponse {
  website_id: string;
  total_events: number;
  properties: EventDataPropertySummary[];
  items: EventDataRow[];
}

export interface APIKeyItem {
  id: string;
  user_id: string;
  name: string;
  key_prefix: string;
  scopes: string[];
  expires_at?: string;
  revoked_at?: string;
  created_at: string;
}

export interface IssuedAPIKeyResponse {
  key: APIKeyItem;
  raw_key: string;
}

export interface SegmentFilterRule {
  column: string;
  op: "eq" | "neq" | "regex";
  value: string;
}

export interface SegmentItem {
  id: string;
  website_id: string;
  created_by: string;
  kind: "segment" | "cohort";
  name: string;
  parameters: {
    filters: SegmentFilterRule[];
    date_range_days?: number;
  };
  created_at: string;
}

export interface AnnotationItem {
  id: string;
  website_id: string;
  created_by: string;
  event_date: string;
  title: string;
  note: string;
  created_at: string;
}

export interface ReplaySessionItem {
  website_id: string;
  session_id: string;
  entry_url: string;
  started_at: string;
  ended_at: string;
  duration_ms: number;
  chunk_count: number;
  event_count: number;
  total_bytes: number;
}

export interface ReplayChunkManifest {
  id: string;
  website_id: string;
  session_id: string;
  chunk_index: number;
  byte_length: number;
  event_count: number;
  encoding: string;
  started_at: string;
  ended_at: string;
}

export interface HeatmapPointItem {
  rx: number;
  ry: number;
  page_w: number;
  page_h: number;
  viewport_w: number;
  viewport_h: number;
  selector: string;
  el_rel_x: number;
  el_rel_y: number;
  clicks: number;
}

export interface HeatmapSnapshotInfo {
  id: string;
  url_path: string;
  page_w: number;
  page_h: number;
  viewport_w: number;
  viewport_h: number;
  byte_length: number;
  captured_at: string;
}

export interface HeatmapQueryResponse {
  website_id: string;
  url_path: string;
  available_urls: string[];
  total_clicks: number;
  points: HeatmapPointItem[];
  snapshot?: HeatmapSnapshotInfo;
}

export interface ShareScope {
  name: string;
  domain: string;
  report_timezone: string;
  share_id: string;
}

export interface SharedOverviewResponse {
  website: ShareScope;
  stats: OverviewStats;
  series: TimeSeriesPoint[];
  active_visitors: number;
  top_pages: MetricItem[];
  countries: MetricItem[];
  regions: MetricItem[];
  cities: MetricItem[];
}

export interface OverviewStats {
  website_id: string;
  timezone: string;
  route_used: "site_tz_bitmap" | "utc_hourly_splice" | "hypercore_exact";
  pageviews: number;
  events: number;
  visitors: number;
  visits: number;
  bounces: number;
  total_duration_sec: number;
}

export interface TimeSeriesPoint {
  date: string;
  pageviews: number;
  visitors: number;
}

export interface TimeSeriesResponse {
  website_id: string;
  timezone: string;
  route_used: "site_tz_bitmap" | "utc_hourly_splice" | "hypercore_exact";
  series: TimeSeriesPoint[];
}

export interface ActiveVisitorsResponse {
  website_id: string;
  visitors: number;
  window_minutes: number;
}

export interface MetricItem {
  value: string;
  pageviews: number;
  visitors: number;
  country?: string;
  region?: string;
  latitude?: number;
  longitude?: number;
}

export interface SessionSummaryItem {
  visit_id: string;
  session_seq: number;
  started_at: string;
  ended_at: string;
  pageviews: number;
  events: number;
  entry_path: string;
  exit_path: string;
  browser: string;
  os: string;
  device: string;
  country: string;
  region: string;
  city: string;
  referrer_domain: string;
}

export interface EventDetailItem {
  event_id: string;
  visit_id: string;
  session_seq: number;
  event_type: number;
  url_path: string;
  referrer_domain: string;
  browser: string;
  os: string;
  device: string;
  country: string;
  region: string;
  city: string;
  utm_source: string;
  event_name: string;
  props?: Record<string, unknown> | null;
  created_at: string;
}

export interface ErrorIssueItem {
  id: string;
  website_id: string;
  fingerprint: string;
  name: string;
  message: string;
  normalized_stack: string;
  status: "open" | "resolved" | "ignored";
  occurrences: number;
  affected_sessions: number;
  first_seen_at: string;
  last_seen_at: string;
  last_url_path: string;
  last_release: string;
}

export interface ErrorEventItem {
  id: string;
  issue_id: string;
  website_id: string;
  session_id: string;
  url_path: string;
  name: string;
  message: string;
  raw_stack: string;
  release: string;
  environment: string;
  browser: string;
  os: string;
  device: string;
  metadata: Record<string, unknown>;
  occurred_at: string;
}

export interface VitalMetricSummary {
  metric_name: "LCP" | "INP" | "CLS" | "FCP" | "TTFB";
  samples: number;
  p50: number;
  p75: number;
  p95: number;
  good_count: number;
  needs_improvement_count: number;
  poor_count: number;
  good_rate: number;
  p75_rating: "good" | "needs-improvement" | "poor";
}

export interface VitalPathBreakdown {
  url_path: string;
  samples: number;
  lcp_p75?: number;
  inp_p75?: number;
  cls_p75?: number;
  fcp_p75?: number;
  ttfb_p75?: number;
  poor_rate: number;
}

export interface VitalsReportResponse {
  website_id: string;
  url_path?: string;
  total_samples: number;
  metrics: VitalMetricSummary[];
  paths: VitalPathBreakdown[];
}

export interface WorkspaceLinkItem {
  id: string;
  website_id: string;
  kind: "link" | "pixel";
  name: string;
  slug: string;
  target_url: string;
  enabled: boolean;
  hit_count: number;
  created_by: string;
  created_at: string;
  updated_at: string;
}

export interface WorkspaceLinkHitItem {
  id: string;
  link_id: string;
  website_id: string;
  referrer_domain: string;
  user_agent: string;
  created_at: string;
}

export interface BoardWidgetSpec {
  type: string;
  label: string;
  category: string;
  default_col_span: number;
}

export interface BoardWidgetConfig {
  id: string;
  type: string;
  title: string;
  col_span: number;
  row_span: number;
  config?: Record<string, unknown>;
}

export interface WorkspaceBoardItem {
  id: string;
  website_id: string;
  name: string;
  description: string;
  widgets: BoardWidgetConfig[];
  created_by: string;
  created_at: string;
  updated_at: string;
}

export interface Security2FAStatus {
  enabled: boolean;
  enrolled: boolean;
  remaining_recovery_codes: number;
  available_step_up_methods: string[];
}

export interface TOTPEnrollmentResponse {
  secret: string;
  otpauth_uri: string;
  issuer: string;
  period: number;
  digits: number;
}

export interface TOTPEnableResponse {
  enabled: boolean;
  recovery_codes: string[];
}

export interface StepUpTicketResponse {
  ticket: string;
  scene: string;
  method: string;
  expires_at: string;
}

export interface PlatformRuntimeSettings {
  allow_public_registration: boolean;
  default_data_retention_days: number;
  max_events_per_minute_per_site: number;
  replay_sample_rate: number;
  allowed_webhook_domains: string[];
  require_step_up_for_admin_writes: boolean;
  updated_at?: string;
}

export interface PlatformSettingsResponse {
  settings: PlatformRuntimeSettings;
  refresh_interval_seconds: number;
}

// 使用 Host-Only HttpOnly Cookie 鉴权时的占位令牌标识，请求层将省略 Authorization 头而依赖同源 Cookie。
export const COOKIE_AUTH_TOKEN = "__cookie__";

const AUTH_BROADCAST_CHANNEL = "umami_auth_sync";
const AUTH_REFRESH_LOCK_NAME = "umami_auth_refresh_lock";
const AUTH_SURFACE_PATHS = new Set([
  "/v1/iam/authn/me/login",
  "/v1/iam/authn/me/register",
  "/v1/iam/authn/me/refresh",
  "/v1/iam/authn/me/logout",
]);

interface AuthLifecycleCallbacks {
  onTokenRefreshed?: (res: LoginResponse) => void;
  onSessionExpired?: () => void;
}

type AuthSyncMessage =
  | { type: "refreshed"; payload: LoginResponse }
  | { type: "logout" };

let latestAccessToken: string | null = null;
let inFlightRefresh: Promise<string | null> | null = null;
let authCallbacks: AuthLifecycleCallbacks = {};
let authChannel: BroadcastChannel | null = null;

function ensureAuthChannel(): BroadcastChannel | null {
  if (typeof window === "undefined" || typeof BroadcastChannel === "undefined") {
    return null;
  }
  if (!authChannel) {
    authChannel = new BroadcastChannel(AUTH_BROADCAST_CHANNEL);
    authChannel.onmessage = (ev: MessageEvent<AuthSyncMessage>) => {
      const msg = ev.data;
      if (!msg || typeof msg !== "object") return;
      if (msg.type === "refreshed" && msg.payload?.access_token) {
        latestAccessToken = msg.payload.access_token;
        authCallbacks.onTokenRefreshed?.(msg.payload);
      } else if (msg.type === "logout") {
        latestAccessToken = null;
        authCallbacks.onSessionExpired?.();
      }
    };
  }
  return authChannel;
}

export function registerAuthLifecycle(callbacks: AuthLifecycleCallbacks): () => void {
  authCallbacks = callbacks;
  ensureAuthChannel();
  return () => {
    authCallbacks = {};
  };
}

export function setActiveAccessToken(token: string | null) {
  if (!token || token === COOKIE_AUTH_TOKEN) {
    latestAccessToken = null;
    return;
  }
  latestAccessToken = token;
}

export function getActiveAccessToken(): string | null {
  return latestAccessToken;
}

export function broadcastAuthLogout() {
  latestAccessToken = null;
  try {
    ensureAuthChannel()?.postMessage({ type: "logout" } satisfies AuthSyncMessage);
  } catch {
    // 忽略跨标签广播异常。
  }
}

async function withCrossTabRefreshLock<T>(fn: () => Promise<T>): Promise<T> {
  if (typeof navigator !== "undefined" && navigator.locks && typeof navigator.locks.request === "function") {
    return navigator.locks.request(AUTH_REFRESH_LOCK_NAME, fn);
  }
  return fn();
}

function isAuthSurfaceUrl(url: string): boolean {
  const pathOnly = url.split("?")[0];
  return AUTH_SURFACE_PATHS.has(pathOnly);
}

// 401 单飞续签（标签页内 Promise 去重 + 跨标签页 Web Locks 互斥），防止并发请求触发 Refresh CAS 重放撤销。
async function refreshAccessTokenSingleFlight(failedToken: string | null): Promise<string | null> {
  if (latestAccessToken && latestAccessToken !== failedToken) {
    return latestAccessToken;
  }
  if (inFlightRefresh) {
    return inFlightRefresh;
  }

  inFlightRefresh = withCrossTabRefreshLock(async () => {
    if (latestAccessToken && latestAccessToken !== failedToken) {
      return latestAccessToken;
    }
    try {
      const res = await fetch("/v1/iam/authn/me/refresh", {
        method: "POST",
        credentials: "same-origin",
      });
      if (!res.ok) {
        latestAccessToken = null;
        authCallbacks.onSessionExpired?.();
        return null;
      }
      const data = (await res.json()) as LoginResponse;
      if (!data.access_token) {
        latestAccessToken = null;
        authCallbacks.onSessionExpired?.();
        return null;
      }
      latestAccessToken = data.access_token;
      authCallbacks.onTokenRefreshed?.(data);
      try {
        ensureAuthChannel()?.postMessage({ type: "refreshed", payload: data } satisfies AuthSyncMessage);
      } catch {
        // 忽略跨标签广播异常。
      }
      return data.access_token;
    } catch {
      return null;
    }
  }).finally(() => {
    inFlightRefresh = null;
  });

  return inFlightRefresh;
}

async function fetchWithAuth(url: string, init: RequestInit = {}, token?: string): Promise<Response> {
  const buildHeaders = (bearer: string | null): Headers => {
    const headers = new Headers(init.headers);
    if (init.body && !headers.has("Content-Type")) {
      headers.set("Content-Type", "application/json");
    }
    if (bearer) {
      headers.set("Authorization", `Bearer ${bearer}`);
    } else {
      headers.delete("Authorization");
    }
    return headers;
  };

  const wantsAuth = Boolean(token);
  const initialBearer = wantsAuth
    ? latestAccessToken || (token && token !== COOKIE_AUTH_TOKEN ? token : null)
    : null;

  let res = await fetch(url, {
    ...init,
    headers: buildHeaders(initialBearer),
    credentials: "same-origin",
  });

  if (res.status === 401 && wantsAuth && !isAuthSurfaceUrl(url)) {
    const refreshed = await refreshAccessTokenSingleFlight(initialBearer);
    if (refreshed) {
      res = await fetch(url, {
        ...init,
        headers: buildHeaders(refreshed),
        credentials: "same-origin",
      });
    }
  }
  return res;
}

async function requestJson<T>(url: string, init: RequestInit = {}, token?: string): Promise<T> {
  const res = await fetchWithAuth(url, init, token);
  const text = await res.text();
  const data = text ? (JSON.parse(text) as unknown) : {};
  if (!res.ok) {
    const errBody = data as Partial<ApiErrorBody>;
    throw new Error(errBody.message || `HTTP ${res.status}`);
  }
  return data as T;
}

export function loginWithPassword(username: string, password: string): Promise<LoginResponse> {
  return requestJson<LoginResponse>("/v1/iam/authn/me/login", {
    method: "POST",
    body: JSON.stringify({ username, password }),
  });
}

export function registerWithPassword(username: string, password: string): Promise<LoginResponse> {
  return requestJson<LoginResponse>("/v1/iam/authn/me/register", {
    method: "POST",
    body: JSON.stringify({ username, password }),
  });
}

export function logoutSession(token: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>("/v1/iam/authn/me/logout", { method: "POST" }, token);
}

export function fetchMyProfile(token: string): Promise<UserProfile> {
  return requestJson<UserProfile>("/v1/iam/user/me", {}, token);
}

export function changeMyPassword(
  token: string,
  payload: { current_password: string; new_password: string },
): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(
    "/v1/iam/user/me/password",
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function adminListUsers(
  token: string,
  params?: { q?: string; limit?: number; offset?: number },
): Promise<{ items: UserProfile[]; total: number }> {
  const qs = new URLSearchParams();
  if (params?.q) qs.set("q", params.q);
  if (params?.limit) qs.set("limit", String(params.limit));
  if (params?.offset) qs.set("offset", String(params.offset));
  const suffix = qs.toString() ? `?${qs}` : "";
  return requestJson<{ items: UserProfile[]; total: number }>(`/v1/iam/user/admin${suffix}`, {}, token);
}

export function adminCreateUser(
  token: string,
  payload: { username: string; password: string; role: SystemRole },
): Promise<UserProfile> {
  return requestJson<UserProfile>(
    "/v1/iam/user/admin",
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function adminUpdateUser(
  token: string,
  userId: string,
  payload: { role?: SystemRole; disabled?: boolean; password?: string },
): Promise<UserProfile> {
  return requestJson<UserProfile>(
    `/v1/iam/user/admin/${userId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function adminDeleteUser(token: string, userId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/iam/user/admin/${userId}`, { method: "DELETE" }, token);
}

export interface OverviewFilterParams {
  url_path?: string;
  referrer_domain?: string;
  country?: string;
  region?: string;
  city?: string;
  browser?: string;
  os?: string;
  device?: string;
  utm_source?: string;
  event_name?: string;
  referrer_neq?: string;
  url_regex?: string;
}

function appendOverviewFilters(qs: URLSearchParams, filters?: OverviewFilterParams) {
  if (!filters) return;
  for (const [k, v] of Object.entries(filters)) {
    if (v && v.trim() !== "") {
      qs.set(k, v.trim());
    }
  }
}

export function listWebsites(token: string): Promise<{ items: WebsiteItem[] }> {
  return requestJson<{ items: WebsiteItem[] }>("/v1/workspace/website/me", {}, token);
}

export function createWebsite(
  token: string,
  payload: { name: string; domain: string; report_timezone?: string; team_id?: string | null },
): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    "/v1/workspace/website/me",
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function updateWebsite(
  token: string,
  websiteId: string,
  payload: { name?: string; domain?: string; report_timezone?: string },
): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/me/${websiteId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteWebsite(token: string, websiteId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/workspace/website/me/${websiteId}`, { method: "DELETE" }, token);
}

export function resetWebsiteData(token: string, websiteId: string): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(`/v1/workspace/website/me/${websiteId}/reset`, { method: "POST" }, token);
}

export function updateWebsiteShare(token: string, websiteId: string, enabled: boolean): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/me/${websiteId}/share`,
    {
      method: "PATCH",
      body: JSON.stringify({ enabled }),
    },
    token,
  );
}

export function assignWebsiteTeam(token: string, websiteId: string, teamId: string | null): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/me/${websiteId}/team`,
    {
      method: "PATCH",
      body: JSON.stringify({ team_id: teamId }),
    },
    token,
  );
}

export function listMyTeams(token: string): Promise<{ items: TeamMembershipView[] }> {
  return requestJson<{ items: TeamMembershipView[] }>("/v1/iam/team/me", {}, token);
}

export function createTeam(token: string, name: string): Promise<TeamMembershipView> {
  return requestJson<TeamMembershipView>(
    "/v1/iam/team/me",
    {
      method: "POST",
      body: JSON.stringify({ name }),
    },
    token,
  );
}

export function joinTeamByCode(token: string, accessCode: string): Promise<TeamMembershipView> {
  return requestJson<TeamMembershipView>(
    "/v1/iam/team/me/memberships",
    {
      method: "POST",
      body: JSON.stringify({ access_code: accessCode }),
    },
    token,
  );
}

export function listTeamMembers(token: string, teamId: string): Promise<{ items: TeamMemberDetail[] }> {
  return requestJson<{ items: TeamMemberDetail[] }>(`/v1/iam/team/me/${teamId}/members`, {}, token);
}

export function addTeamMember(
  token: string,
  teamId: string,
  username: string,
  role: TeamRole,
): Promise<TeamMemberDetail> {
  return requestJson<TeamMemberDetail>(
    `/v1/iam/team/me/${teamId}/members`,
    {
      method: "POST",
      body: JSON.stringify({ username, role }),
    },
    token,
  );
}

export function updateTeamMemberRole(
  token: string,
  teamId: string,
  userId: string,
  role: TeamRole,
): Promise<TeamMemberDetail> {
  return requestJson<TeamMemberDetail>(
    `/v1/iam/team/me/${teamId}/members/${userId}`,
    {
      method: "PATCH",
      body: JSON.stringify({ role }),
    },
    token,
  );
}

export function removeTeamMember(token: string, teamId: string, userId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/iam/team/me/${teamId}/members/${userId}`, { method: "DELETE" }, token);
}

export function rotateTeamAccessCode(token: string, teamId: string): Promise<TeamMembershipView> {
  return requestJson<TeamMembershipView>(`/v1/iam/team/me/${teamId}/access-code`, { method: "POST" }, token);
}

export function runFunnelReport(
  token: string,
  websiteId: string,
  payload: { start_at: string; end_at: string; window_minutes: number; steps: FunnelStepInput[] },
): Promise<FunnelResponse> {
  return requestJson<FunnelResponse>(
    `/v1/analytics/report/me/${websiteId}/funnel`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function fetchRetentionReport(
  token: string,
  websiteId: string,
  params: { startAt: string; endAt: string; tz: string; maxDays?: number },
): Promise<RetentionResponse> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    tz: params.tz,
    max_days: String(params.maxDays ?? 7),
  });
  return requestJson<RetentionResponse>(`/v1/analytics/report/me/${websiteId}/retention?${qs}`, {}, token);
}

export function runAttributionReport(
  token: string,
  websiteId: string,
  payload: {
    start_at: string;
    end_at: string;
    model: "first_touch" | "last_touch";
    channel: "referrer_domain" | "utm_source";
    goal_type: ReportStepType;
    goal_value: string;
    lookback_days: number;
  },
): Promise<AttributionResponse> {
  return requestJson<AttributionResponse>(
    `/v1/analytics/report/me/${websiteId}/attribution`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function runGoalsReport(
  token: string,
  websiteId: string,
  payload: { start_at: string; end_at: string; goals: GoalSpecInput[] },
): Promise<GoalsResponse> {
  return requestJson<GoalsResponse>(
    `/v1/analytics/report/me/${websiteId}/goals`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function runJourneyReport(
  token: string,
  websiteId: string,
  payload: {
    start_at: string;
    end_at: string;
    steps: number;
    start_path?: string;
    end_path?: string;
    limit?: number;
  },
): Promise<JourneyResponse> {
  return requestJson<JourneyResponse>(
    `/v1/analytics/report/me/${websiteId}/journey`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function listAPIKeys(token: string): Promise<{ items: APIKeyItem[] }> {
  return requestJson<{ items: APIKeyItem[] }>("/v1/iam/apikey/me", {}, token);
}

export function createAPIKey(
  token: string,
  payload: { name: string; scopes: string[]; expires_in_days?: number },
): Promise<IssuedAPIKeyResponse> {
  return requestJson<IssuedAPIKeyResponse>(
    "/v1/iam/apikey/me",
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function revokeAPIKey(token: string, keyId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/iam/apikey/me/${keyId}`, { method: "DELETE" }, token);
}

export function listSegments(token: string, websiteId: string, kind?: "segment" | "cohort"): Promise<{ items: SegmentItem[] }> {
  const qs = kind ? `?kind=${kind}` : "";
  return requestJson<{ items: SegmentItem[] }>(`/v1/workspace/segment/me/${websiteId}/segments${qs}`, {}, token);
}

export function createSegment(
  token: string,
  websiteId: string,
  payload: {
    kind: "segment" | "cohort";
    name: string;
    parameters: { filters: SegmentFilterRule[]; date_range_days?: number };
  },
): Promise<SegmentItem> {
  return requestJson<SegmentItem>(
    `/v1/workspace/segment/me/${websiteId}/segments`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteSegment(token: string, websiteId: string, segmentId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/workspace/segment/me/${websiteId}/segments/${segmentId}`, { method: "DELETE" }, token);
}

export function listAnnotations(token: string, websiteId: string): Promise<{ items: AnnotationItem[] }> {
  return requestJson<{ items: AnnotationItem[] }>(`/v1/workspace/segment/me/${websiteId}/annotations`, {}, token);
}

export function createAnnotation(
  token: string,
  websiteId: string,
  payload: { event_date: string; title: string; note: string },
): Promise<AnnotationItem> {
  return requestJson<AnnotationItem>(
    `/v1/workspace/segment/me/${websiteId}/annotations`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteAnnotation(token: string, websiteId: string, annotationId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(
    `/v1/workspace/segment/me/${websiteId}/annotations/${annotationId}`,
    { method: "DELETE" },
    token,
  );
}

export function postRecordPayload(payload: Record<string, unknown>): Promise<{ ok: boolean; kind: string; session_id?: string; queued: number }> {
  return requestJson<{ ok: boolean; kind: string; session_id?: string; queued: number }>("/api/record", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function listReplaySessions(token: string, websiteId: string): Promise<{ items: ReplaySessionItem[] }> {
  return requestJson<{ items: ReplaySessionItem[] }>(`/v1/analytics/experience/me/${websiteId}/replays`, {}, token);
}

export function listReplayChunks(
  token: string,
  websiteId: string,
  sessionId: string,
): Promise<{ items: ReplayChunkManifest[] }> {
  return requestJson<{ items: ReplayChunkManifest[] }>(
    `/v1/analytics/experience/me/${websiteId}/replays/${sessionId}/chunks`,
    {},
    token,
  );
}

export function fetchReplayChunkEvents<T = unknown>(
  token: string,
  websiteId: string,
  sessionId: string,
  chunkId: string,
): Promise<T[]> {
  return requestJson<T[]>(
    `/v1/analytics/experience/me/${websiteId}/replays/${sessionId}/chunks/${chunkId}/stream`,
    {},
    token,
  );
}

export function fetchHeatmapData(
  token: string,
  websiteId: string,
  urlPath?: string,
): Promise<HeatmapQueryResponse> {
  const qs = new URLSearchParams();
  if (urlPath) qs.set("url_path", urlPath);
  return requestJson<HeatmapQueryResponse>(`/v1/analytics/experience/me/${websiteId}/heatmaps?${qs}`, {}, token);
}

export async function fetchHeatmapSnapshotHtml(token: string, websiteId: string, urlPath: string): Promise<string> {
  const qs = new URLSearchParams({ url_path: urlPath });
  const res = await fetchWithAuth(`/v1/analytics/experience/me/${websiteId}/heatmaps/snapshot?${qs}`, {}, token);
  if (!res.ok) {
    throw new Error(`HTTP ${res.status}`);
  }
  return res.text();
}

export function postErrorReport(payload: Record<string, unknown>): Promise<{ accepted: boolean; fingerprint: string }> {
  return requestJson<{ accepted: boolean; fingerprint: string }>("/api/error", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function postVitalsReport(payload: Record<string, unknown>): Promise<{ accepted: number }> {
  return requestJson<{ accepted: number }>("/api/vitals", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export function listErrorIssues(
  token: string,
  websiteId: string,
  status?: string,
): Promise<{ items: ErrorIssueItem[] }> {
  const qs = new URLSearchParams();
  if (status && status !== "all") {
    qs.set("status", status);
  }
  const suffix = qs.toString() ? `?${qs}` : "";
  return requestJson<{ items: ErrorIssueItem[] }>(`/v1/analytics/experience/me/${websiteId}/errors${suffix}`, {}, token);
}

export function listErrorEvents(
  token: string,
  websiteId: string,
  issueId: string,
): Promise<{ items: ErrorEventItem[] }> {
  return requestJson<{ items: ErrorEventItem[] }>(
    `/v1/analytics/experience/me/${websiteId}/errors/${issueId}/events`,
    {},
    token,
  );
}

export function updateErrorIssueStatus(
  token: string,
  websiteId: string,
  issueId: string,
  status: "open" | "resolved" | "ignored",
): Promise<ErrorIssueItem> {
  return requestJson<ErrorIssueItem>(
    `/v1/analytics/experience/me/${websiteId}/errors/${issueId}`,
    {
      method: "PATCH",
      body: JSON.stringify({ status }),
    },
    token,
  );
}

export function fetchVitalsReport(
  token: string,
  websiteId: string,
  urlPath?: string,
): Promise<VitalsReportResponse> {
  const qs = new URLSearchParams();
  if (urlPath) {
    qs.set("url_path", urlPath);
  }
  const suffix = qs.toString() ? `?${qs}` : "";
  return requestJson<VitalsReportResponse>(`/v1/analytics/experience/me/${websiteId}/vitals${suffix}`, {}, token);
}

export function listWorkspaceLinks(
  token: string,
  websiteId: string,
  kind?: "link" | "pixel",
): Promise<{ items: WorkspaceLinkItem[] }> {
  const qs = kind ? `?kind=${kind}` : "";
  return requestJson<{ items: WorkspaceLinkItem[] }>(`/v1/workspace/link/me/${websiteId}${qs}`, {}, token);
}

export function createWorkspaceLink(
  token: string,
  websiteId: string,
  payload: { kind: "link" | "pixel"; name: string; slug?: string; target_url?: string },
): Promise<WorkspaceLinkItem> {
  return requestJson<WorkspaceLinkItem>(
    `/v1/workspace/link/me/${websiteId}`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function updateWorkspaceLink(
  token: string,
  websiteId: string,
  linkId: string,
  payload: { name?: string; target_url?: string; enabled?: boolean },
): Promise<WorkspaceLinkItem> {
  return requestJson<WorkspaceLinkItem>(
    `/v1/workspace/link/me/${websiteId}/${linkId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteWorkspaceLink(token: string, websiteId: string, linkId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/workspace/link/me/${websiteId}/${linkId}`, { method: "DELETE" }, token);
}

export function listWorkspaceLinkHits(
  token: string,
  websiteId: string,
  linkId: string,
): Promise<{ items: WorkspaceLinkHitItem[] }> {
  return requestJson<{ items: WorkspaceLinkHitItem[] }>(
    `/v1/workspace/link/me/${websiteId}/${linkId}/hits`,
    {},
    token,
  );
}

export function listWorkspaceBoards(
  token: string,
  websiteId: string,
): Promise<{ items: WorkspaceBoardItem[]; catalog: BoardWidgetSpec[] }> {
  return requestJson<{ items: WorkspaceBoardItem[]; catalog: BoardWidgetSpec[] }>(
    `/v1/workspace/board/me/${websiteId}`,
    {},
    token,
  );
}

export function createWorkspaceBoard(
  token: string,
  websiteId: string,
  payload: { name: string; description?: string; widgets: BoardWidgetConfig[] },
): Promise<WorkspaceBoardItem> {
  return requestJson<WorkspaceBoardItem>(
    `/v1/workspace/board/me/${websiteId}`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function updateWorkspaceBoard(
  token: string,
  websiteId: string,
  boardId: string,
  payload: { name?: string; description?: string; widgets?: BoardWidgetConfig[] },
): Promise<WorkspaceBoardItem> {
  return requestJson<WorkspaceBoardItem>(
    `/v1/workspace/board/me/${websiteId}/${boardId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteWorkspaceBoard(token: string, websiteId: string, boardId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/workspace/board/me/${websiteId}/${boardId}`, { method: "DELETE" }, token);
}

export function getSecurity2FAStatus(token: string): Promise<Security2FAStatus> {
  return requestJson<Security2FAStatus>("/v1/iam/security/me/2fa/status", {}, token);
}

export function enrollSecurityTOTP(token: string, account?: string): Promise<TOTPEnrollmentResponse> {
  return requestJson<TOTPEnrollmentResponse>(
    "/v1/iam/security/me/2fa/enroll",
    {
      method: "POST",
      body: JSON.stringify({ account: account || "" }),
    },
    token,
  );
}

export function enableSecurityTOTP(token: string, code: string): Promise<TOTPEnableResponse> {
  return requestJson<TOTPEnableResponse>(
    "/v1/iam/security/me/2fa/enable",
    {
      method: "POST",
      body: JSON.stringify({ code }),
    },
    token,
  );
}

export function verifySecurityFactor(
  token: string,
  method: "totp" | "recovery_code",
  code: string,
): Promise<{ verified: boolean; method: string }> {
  return requestJson<{ verified: boolean; method: string }>(
    "/v1/iam/security/me/2fa/verify",
    {
      method: "POST",
      body: JSON.stringify({ method, code }),
    },
    token,
  );
}

export function issueStepUpTicket(
  token: string,
  payload: { scene: string; method: "totp" | "recovery_code"; code: string },
): Promise<StepUpTicketResponse> {
  return requestJson<StepUpTicketResponse>(
    "/v1/iam/security/me/step-up",
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function disableSecurityTOTP(token: string, stepUpTicket: string): Promise<{ enabled: boolean }> {
  return requestJson<{ enabled: boolean }>(
    "/v1/iam/security/me/2fa/disable",
    {
      method: "POST",
      headers: {
        "X-Umami-Confirm": "me.iam.security.write",
        "X-Umami-Step-Up": stepUpTicket,
      },
    },
    token,
  );
}

export function getPlatformSettings(token: string): Promise<PlatformSettingsResponse> {
  return requestJson<PlatformSettingsResponse>("/v1/platform/settings/admin", {}, token);
}

export function updatePlatformSettings(
  token: string,
  settings: PlatformRuntimeSettings,
  stepUpTicket?: string,
): Promise<PlatformSettingsResponse> {
  const headers: Record<string, string> = {
    "X-Umami-Confirm": "platform.settings.write",
  };
  if (stepUpTicket && stepUpTicket.trim() !== "") {
    headers["X-Umami-Step-Up"] = stepUpTicket.trim();
  }
  return requestJson<PlatformSettingsResponse>(
    "/v1/platform/settings/admin",
    {
      method: "PATCH",
      headers,
      body: JSON.stringify(settings),
    },
    token,
  );
}

export function fetchSharedOverview(
  slug: string,
  params: {
    startAt: string;
    endAt: string;
    tz?: string;
    country?: string;
    region?: string;
    city?: string;
  },
): Promise<SharedOverviewResponse> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
  });
  if (params.tz) {
    qs.set("tz", params.tz);
  }
  if (params.country) {
    qs.set("country", params.country);
  }
  if (params.region) {
    qs.set("region", params.region);
  }
  if (params.city) {
    qs.set("city", params.city);
  }
  return requestJson<SharedOverviewResponse>(`/api/share/${encodeURIComponent(slug)}/overview?${qs}`);
}

export function fetchOverviewStats(
  token: string,
  websiteId: string,
  params: { startAt: string; endAt: string; tz: string; referrerNeq?: string; filters?: OverviewFilterParams },
): Promise<OverviewStats> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    tz: params.tz,
  });
  if (params.referrerNeq) qs.set("referrer_neq", params.referrerNeq);
  appendOverviewFilters(qs, params.filters);
  return requestJson<OverviewStats>(`/v1/analytics/overview/me/${websiteId}/stats?${qs}`, {}, token);
}

export function fetchOverviewTimeSeries(
  token: string,
  websiteId: string,
  params: { startAt: string; endAt: string; tz: string; filters?: OverviewFilterParams },
): Promise<TimeSeriesResponse> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    tz: params.tz,
  });
  appendOverviewFilters(qs, params.filters);
  return requestJson<TimeSeriesResponse>(`/v1/analytics/overview/me/${websiteId}/timeseries?${qs}`, {}, token);
}

export function fetchActiveVisitors(token: string, websiteId: string): Promise<ActiveVisitorsResponse> {
  return requestJson<ActiveVisitorsResponse>(`/v1/analytics/overview/me/${websiteId}/active`, {}, token);
}

export function fetchOverviewMetrics(
  token: string,
  websiteId: string,
  params: { startAt: string; endAt: string; dimension: string; limit?: number; filters?: OverviewFilterParams },
): Promise<{ dimension: string; items: MetricItem[] }> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    type: params.dimension,
    limit: String(params.limit ?? 10),
  });
  appendOverviewFilters(qs, params.filters);
  return requestJson<{ dimension: string; items: MetricItem[] }>(
    `/v1/analytics/overview/me/${websiteId}/metrics?${qs}`,
    {},
    token,
  );
}

export function fetchOverviewSessions(
  token: string,
  websiteId: string,
  params: {
    startAt: string;
    endAt: string;
    limit?: number;
    offset?: number;
    q?: string;
    filters?: OverviewFilterParams;
  },
): Promise<{ total: number; items: SessionSummaryItem[] }> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    limit: String(params.limit ?? 25),
    offset: String(params.offset ?? 0),
  });
  if (params.q && params.q.trim() !== "") {
    qs.set("q", params.q.trim());
  }
  appendOverviewFilters(qs, params.filters);
  return requestJson<{ total: number; items: SessionSummaryItem[] }>(
    `/v1/analytics/overview/me/${websiteId}/sessions?${qs}`,
    {},
    token,
  );
}

export function fetchOverviewEvents(
  token: string,
  websiteId: string,
  params: {
    startAt: string;
    endAt: string;
    limit?: number;
    offset?: number;
    q?: string;
    eventType?: 1 | 2;
    visitId?: string;
    filters?: OverviewFilterParams;
  },
): Promise<{ total: number; items: EventDetailItem[] }> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    limit: String(params.limit ?? 25),
    offset: String(params.offset ?? 0),
  });
  if (params.q && params.q.trim() !== "") {
    qs.set("q", params.q.trim());
  }
  if (params.eventType === 1 || params.eventType === 2) {
    qs.set("event_type", String(params.eventType));
  }
  if (params.visitId && params.visitId.trim() !== "") {
    qs.set("visit_id", params.visitId.trim());
  }
  appendOverviewFilters(qs, params.filters);
  return requestJson<{ total: number; items: EventDetailItem[] }>(
    `/v1/analytics/overview/me/${websiteId}/events?${qs}`,
    {},
    token,
  );
}

export function fetchOverviewEventData(
  token: string,
  websiteId: string,
  params: {
    startAt: string;
    endAt: string;
    eventName?: string;
    propertyKey?: string;
    limit?: number;
    filters?: OverviewFilterParams;
  },
): Promise<EventDataResponse> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    limit: String(params.limit ?? 100),
  });
  if (params.eventName && params.eventName.trim() !== "") {
    qs.set("event_name", params.eventName.trim());
  }
  if (params.propertyKey && params.propertyKey.trim() !== "") {
    qs.set("property_key", params.propertyKey.trim());
  }
  appendOverviewFilters(qs, params.filters);
  return requestJson<EventDataResponse>(
    `/v1/analytics/overview/me/${websiteId}/event-data?${qs}`,
    {},
    token,
  );
}

export function sendLiveBeaconEvent(websiteId: string, urlPath: string, eventName?: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>("/api/send", {
    method: "POST",
    body: JSON.stringify({
      type: "event",
      payload: {
        website: websiteId,
        url: urlPath,
        hostname: "demo.umami.local",
        referrer: "https://github.com/umami-software/umami",
        title: "实时联调触发页",
        name: eventName ?? "",
        data: eventName ? { source: "live-dashboard" } : null,
      },
    }),
  });
}
