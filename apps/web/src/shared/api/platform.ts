import { requestJson } from "./http";
import type {
  PlatformRuntimeSettings,
  PlatformSettingsResponse,
  PublicSiteSettings,
  RetentionGCPreview,
  RetentionGCReport,
} from "./types";

export function fetchPublicSiteSettings(): Promise<PublicSiteSettings> {
  return requestJson<PublicSiteSettings>("/v1/platform/settings/public");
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

export function previewPlatformRetention(
  token: string,
  overrides?: { detailDays?: number; summaryDays?: number; hourlyDays?: number },
): Promise<RetentionGCPreview> {
  const qs = new URLSearchParams();
  if (overrides?.detailDays !== undefined) {
    qs.set("detail_days", String(overrides.detailDays));
  }
  if (overrides?.summaryDays !== undefined) {
    qs.set("summary_days", String(overrides.summaryDays));
  }
  if (overrides?.hourlyDays !== undefined) {
    qs.set("hourly_days", String(overrides.hourlyDays));
  }
  const suffix = qs.toString() ? `?${qs}` : "";
  return requestJson<RetentionGCPreview>(`/v1/platform/settings/admin/retention/preview${suffix}`, {}, token);
}

export function runPlatformRetention(token: string, stepUpTicket?: string): Promise<RetentionGCReport> {
  const headers: Record<string, string> = {
    "X-Umami-Confirm": "platform.settings.write",
  };
  if (stepUpTicket && stepUpTicket.trim() !== "") {
    headers["X-Umami-Step-Up"] = stepUpTicket.trim();
  }
  return requestJson<RetentionGCReport>(
    "/v1/platform/settings/admin/retention/run",
    {
      method: "POST",
      headers,
    },
    token,
  );
}


export interface RuntimeHealth {
  sampled_at: string;
  database_status: "ready" | "degraded" | "blocked" | "unknown";
  timescale_version?: string;
  replica_configured: boolean;
  replica_lag_seconds: number | null;
  gc_consecutive_failures: number;
  alerts: { code: string; source: string; level: "critical" | "warning" }[];
  pools: { name: string; acquired: number; capacity: number }[];
  backlog: {
    pending_batches: number;
    rollup_seconds: number;
    pending_backfills: number;
    backfill_seconds: number;
    failed_compression_jobs: number;
  } | null;
  queues: {
    name: string;
    persistent: boolean;
    pending: number;
    oldest_seconds: number;
    capacity?: number;
    used_bytes?: number;
    capacity_bytes?: number;
    flush_failures: number;
    flush_successes: number;
    failure_ratio_5m: number;
    rejected: number;
    dropped: number;
    stopped: boolean;
  }[];
}

export function getRuntimeHealth(token: string, signal: AbortSignal) {
  return requestJson<RuntimeHealth>("/v1/platform/health/admin/runtime", { signal }, token);
}
