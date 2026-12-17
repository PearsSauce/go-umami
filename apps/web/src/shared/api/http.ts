import type { ApiErrorBody, LoginResponse } from "./types";

// 使用 Host-Only HttpOnly Cookie 鉴权时的占位令牌标识，请求层将省略 Authorization 头而依赖同源 Cookie。
export const COOKIE_AUTH_TOKEN = "__cookie__";

const AUTH_BROADCAST_CHANNEL = "umami_auth_sync";
const AUTH_REFRESH_LOCK_NAME = "umami_auth_refresh_lock";
const AUTH_SURFACE_PATHS = new Set([
  "/v1/platform/settings/public",
  "/v1/iam/authn/me/providers",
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

export async function requestJson<T>(url: string, init: RequestInit = {}, token?: string): Promise<T> {
  const res = await fetchWithAuth(url, init, token);
  const text = await res.text();
  const data = text ? (JSON.parse(text) as unknown) : {};
  if (!res.ok) {
    const errBody = data as Partial<ApiErrorBody>;
    throw new Error(errBody.message || `HTTP ${res.status}`);
  }
  return data as T;
}

