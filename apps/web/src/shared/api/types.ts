// 统一控制台 API 客户端：遵循 200 业务本体直出与 {code, message, request_id} 错误形状（规范 §7.3）。

export interface ApiErrorBody {
  code: string;
  message: string;
  request_id?: string;
}

export type SystemRole = "admin" | "user" | "view-only";

export interface UserIdentityView {
  provider: string;
  issuer: string;
  subject: string;
  email: string;
  email_verified: boolean;
  display_name: string;
  avatar_url: string;
  created_at: string;
  updated_at: string;
}

export interface UserProfile {
  id: string;
  username: string;
  display_name?: string;
  email?: string;
  email_verified?: boolean;
  avatar_url?: string;
  role: SystemRole;
  disabled: boolean;
  has_local_password?: boolean;
  identities?: UserIdentityView[];
  created_at: string;
  updated_at: string;
}

export interface OIDCProviderInfo {
  enabled: boolean;
  provider: string;
  display_name: string;
  issuer?: string;
  start_url?: string;
  auto_provision?: boolean;
}

export interface AuthProvidersResponse {
  demo_mode?: boolean;
  local_login_enabled: boolean;
  public_registration_enabled: boolean;
  oidc: OIDCProviderInfo;
}

export interface PublicSiteSettings {
  site_name: string;
  site_subtitle: string;
  site_logo_url: string;
  site_favicon_url: string;
  site_url: string;
  footer_copyright: string;
  icp_beian: string;
  public_security_beian: string;
  login_notice: string;
  default_timezone: string;
  demo_mode: boolean;
}

export const DEFAULT_PUBLIC_SITE_SETTINGS: PublicSiteSettings = {
  site_name: "Umami",
  site_subtitle: "",
  site_logo_url: "",
  site_favicon_url: "",
  site_url: "",
  footer_copyright: "",
  icp_beian: "",
  public_security_beian: "",
  login_notice: "",
  default_timezone: "Asia/Shanghai",
  demo_mode: false,
};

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
  owner_username?: string;
  owner_display_name?: string;
  owner_email?: string;
  team_name?: string;
}

export type TeamRole = "team-owner" | "team-manager" | "team-member" | "team-view-only";

export interface TeamMembershipView {
  id: string;
  name: string;
  role: TeamRole;
  access_code?: string;
  created_at: string;
}

export interface TeamAdminView {
  id: string;
  name: string;
  access_code: string;
  owner_user_id?: string;
  owner_username?: string;
  owner_display_name?: string;
  member_count: number;
  website_count: number;
  my_role?: TeamRole;
  is_member: boolean;
  created_at: string;
}

export interface TeamMemberDetail {
  id: string;
  team_id: string;
  user_id: string;
  username: string;
  display_name?: string;
  email?: string;
  role: TeamRole;
  created_at: string;
}

export interface TeamWebsiteItem {
  id: string;
  name: string;
  domain: string;
  user_id: string;
  owner_username?: string;
  owner_display_name?: string;
  share_id?: string;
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

export interface ReportCoverage {
  coverage?: "full" | "history_gap";
  detail_available_since?: string;
}

export interface FunnelResponse extends ReportCoverage {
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

export interface RetentionResponse extends ReportCoverage {
  website_id: string;
  timezone: string;
  route_used: "site_tz_bitmap" | "utc_hourly_splice" | "hypercore_exact";
  max_days: number;
  rows: RetentionRow[];
}

export interface AttributionItem {
  source_status?: "known" | "direct" | "unknown";
  channel: string;
  conversions: number;
  share: number;
}

export interface AttributionResponse extends ReportCoverage {
  website_id: string;
  model: "first_touch" | "last_touch";
  channel: "referrer_domain" | "utm_source";
  goal_type: ReportStepType;
  goal_value: string;
  lookback_days: number;
  lookback_coverage?: "full" | "history_gap";
  unknown_conversions?: number;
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

export interface GoalsResponse extends ReportCoverage {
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

export interface JourneyResponse extends ReportCoverage {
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
  website_ids?: string[];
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

export interface ShareScope {
  name: string;
  domain: string;
  report_timezone: string;
  share_id: string;
}

export interface SiteLifetimeTotals {
  website_id: string;
  timezone: string;
  first_day?: string;
  archived_before?: string;
  detail_available_since?: string;
  history_gap?: boolean;
  has_archived_history: boolean;
  pageviews: number;
  events: number;
  visitors: number;
  visits: number;
  bounces: number;
  total_duration_sec: number;
}

export interface SharedOverviewResponse {
  website: ShareScope;
  stats: OverviewStats;
  lifetime?: SiteLifetimeTotals;
  granularity?: "day" | "month";
  detail_visitors?: number;
  series: TimeSeriesPoint[];
  active_visitors: number;
  top_pages: MetricItem[];
  countries: MetricItem[];
  regions: MetricItem[];
  cities: MetricItem[];
}

export interface SharedTotalsResponse {
  website: ShareScope;
  lifetime: SiteLifetimeTotals;
  active_visitors: number;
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
  detail_coverage?: "full" | "partial" | "summary_only";
  summary_since?: string;
  detail_available_since?: string;
  history_gap?: boolean;
  archived_before?: string;
  timezone_fallback?: boolean;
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
  granularity?: "day" | "month";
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
  summary_data_retention_days: number;
  hourly_summary_retention_days: number;
  max_events_per_minute_per_site: number;
  allowed_webhook_domains: string[];
  require_step_up_for_admin_writes: boolean;
  site_name: string;
  site_subtitle: string;
  site_logo_url: string;
  site_favicon_url: string;
  site_url: string;
  footer_copyright: string;
  icp_beian: string;
  public_security_beian: string;
  login_notice: string;
  default_timezone: string;
  oidc_auto_provision: boolean;
  oidc_default_role: "user" | "view-only";
  updated_at?: string;
}

export interface RetentionGCPreview {
  detail_retention_days: number;
  dim_retention_days: number;
  hourly_summary_retention_days: number;
  summary_data_retention_days: number;
  detail_cutoff: string;
  effective_detail_cutoff: string;
  dim_cutoff: string;
  hourly_cutoff?: string;
  summary_local_day_cutoff?: string;
  unprocessed_watermark_cap: boolean;
  backfill_watermark_cap?: boolean;
  events_to_delete: number;
  session_seq_to_delete: number;
  dim_rows_to_delete: number;
  visit_rows_to_delete: number;
  hourly_rows_to_delete: number;
  daily_rows_to_fold: number;
  daily_rows_preserved: number;
  archive_sites_count: number;
  telemetry_to_delete: number;
  vitals_to_delete: number;
}

export interface RetentionGCReport {
  cutoff: string;
  effective_detail_cutoff: string;
  unprocessed_watermark_cap: boolean;
  backfill_watermark_cap?: boolean;
  backfilled_daily_rows: number;
  events_deleted: number;
  watermarks_deleted: number;
  session_seq_deleted: number;
  dim_rows_deleted: number;
  visit_rows_deleted: number;
  hourly_rows_deleted: number;
  daily_rows_folded: number;
  rollups_deleted: number;
  telemetry_rows: number;
  vitals_rows: number;
  has_more: boolean;
}

export interface PlatformSettingsResponse {
  settings: PlatformRuntimeSettings;
  app_env?: string;
  refresh_interval_seconds: number;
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

