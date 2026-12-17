import { requestJson } from "./http";
import type {
  ActiveVisitorsResponse,
  AttributionResponse,
  ErrorEventItem,
  ErrorIssueItem,
  EventDataResponse,
  EventDetailItem,
  FunnelResponse,
  FunnelStepInput,
  GoalSpecInput,
  GoalsResponse,
  JourneyResponse,
  MetricItem,
  OverviewFilterParams,
  OverviewStats,
  ReportStepType,
  RetentionResponse,
  SessionSummaryItem,
  SharedOverviewResponse,
  SharedTotalsResponse,
  SiteLifetimeTotals,
  TimeSeriesResponse,
  VitalsReportResponse,
} from "./types";

function appendOverviewFilters(qs: URLSearchParams, filters?: OverviewFilterParams) {
  if (!filters) return;
  for (const [k, v] of Object.entries(filters)) {
    if (v && v.trim() !== "") {
      qs.set(k, v.trim());
    }
  }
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


export function fetchSharedOverview(
  slug: string,
  params: {
    startAt: string;
    endAt: string;
    range?: "all";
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
  if (params.range === "all") {
    qs.set("range", "all");
  }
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

export function fetchSharedTotals(slug: string): Promise<SharedTotalsResponse> {
  return requestJson<SharedTotalsResponse>(`/api/share/${encodeURIComponent(slug)}/totals`);
}

export function fetchWebsiteLifetime(token: string, websiteId: string): Promise<SiteLifetimeTotals> {
  return requestJson<SiteLifetimeTotals>(`/v1/analytics/overview/me/${websiteId}/lifetime`, {}, token);
}

export function fetchOverviewStats(
  token: string,
  websiteId: string,
  params: {
    startAt: string;
    endAt: string;
    range?: "all";
    tz: string;
    referrerNeq?: string;
    filters?: OverviewFilterParams;
  },
): Promise<OverviewStats> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    tz: params.tz,
  });
  if (params.range === "all") qs.set("range", "all");
  if (params.referrerNeq) qs.set("referrer_neq", params.referrerNeq);
  appendOverviewFilters(qs, params.filters);
  return requestJson<OverviewStats>(`/v1/analytics/overview/me/${websiteId}/stats?${qs}`, {}, token);
}

export function fetchOverviewTimeSeries(
  token: string,
  websiteId: string,
  params: { startAt: string; endAt: string; range?: "all"; tz: string; filters?: OverviewFilterParams },
): Promise<TimeSeriesResponse> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    tz: params.tz,
  });
  if (params.range === "all") qs.set("range", "all");
  appendOverviewFilters(qs, params.filters);
  return requestJson<TimeSeriesResponse>(`/v1/analytics/overview/me/${websiteId}/timeseries?${qs}`, {}, token);
}

export function fetchActiveVisitors(token: string, websiteId: string): Promise<ActiveVisitorsResponse> {
  return requestJson<ActiveVisitorsResponse>(`/v1/analytics/overview/me/${websiteId}/active`, {}, token);
}

export function fetchOverviewMetrics(
  token: string,
  websiteId: string,
  params: {
    startAt: string;
    endAt: string;
    range?: "all";
    dimension: string;
    limit?: number;
    filters?: OverviewFilterParams;
  },
): Promise<{ dimension: string; items: MetricItem[] }> {
  const qs = new URLSearchParams({
    start_at: params.startAt,
    end_at: params.endAt,
    type: params.dimension,
    limit: String(params.limit ?? 10),
  });
  if (params.range === "all") qs.set("range", "all");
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
