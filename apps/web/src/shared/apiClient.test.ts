import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  COOKIE_AUTH_TOKEN,
  fetchMyProfile,
  getActiveAccessToken,
  listWebsites,
  loginWithPassword,
  registerAuthLifecycle,
  setActiveAccessToken,
} from "./apiClient";

describe("apiClient 401 single-flight refresh and cookie auth", () => {
  const originalFetch = globalThis.fetch;

  beforeEach(() => {
    setActiveAccessToken(null);
  });

  afterEach(() => {
    globalThis.fetch = originalFetch;
    setActiveAccessToken(null);
    vi.restoreAllMocks();
  });

  it("coalesces concurrent 401 responses into a single refresh call and retries all requests", async () => {
    let refreshCount = 0;
    const seenAuthHeaders: string[] = [];

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const headers = new Headers(init?.headers);
      const auth = headers.get("Authorization") ?? "";

      if (url === "/v1/iam/authn/me/refresh") {
        refreshCount++;
        await new Promise((resolve) => setTimeout(resolve, 15));
        return new Response(
          JSON.stringify({
            access_token: "fresh_jwt_token",
            refresh_token: "rotated_refresh",
            session_no: "sid_1",
            principal_id: "01950000-0000-7000-8000-000000000001",
            role: "admin",
            expires_at: new Date(Date.now() + 900_000).toISOString(),
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }

      seenAuthHeaders.push(`${url}|${auth}`);
      if (auth === "Bearer expired_jwt") {
        return new Response(JSON.stringify({ code: "UNAUTHORIZED", message: "token expired" }), {
          status: 401,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url === "/v1/iam/user/me") {
        return new Response(
          JSON.stringify({
            id: "01950000-0000-7000-8000-000000000001",
            username: "admin",
            role: "admin",
            disabled: false,
            created_at: "2026-12-01T00:00:00Z",
            updated_at: "2026-12-01T00:00:00Z",
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(JSON.stringify({ items: [] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    let refreshedCount = 0;
    const unregister = registerAuthLifecycle({
      onTokenRefreshed: () => {
        refreshedCount++;
      },
    });

    try {
      setActiveAccessToken("expired_jwt");
      const [profile, sitesA, sitesB] = await Promise.all([
        fetchMyProfile("expired_jwt"),
        listWebsites("expired_jwt"),
        listWebsites("expired_jwt"),
      ]);

      expect(profile.username).toBe("admin");
      expect(sitesA.items).toEqual([]);
      expect(sitesB.items).toEqual([]);
      expect(refreshCount).toBe(1);
      expect(refreshedCount).toBe(1);
      expect(getActiveAccessToken()).toBe("fresh_jwt_token");
      expect(seenAuthHeaders.filter((h) => h.endsWith("Bearer fresh_jwt_token")).length).toBe(3);
    } finally {
      unregister();
    }
  });

  it("omits Authorization header for cookie-authenticated bootstrap and notifies expiry when refresh fails", async () => {
    const authHeadersSeen: (string | null)[] = [];
    let expiredCalled = 0;

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const headers = new Headers(init?.headers);
      authHeadersSeen.push(headers.get("Authorization"));
      if (url === "/v1/iam/authn/me/refresh") {
        return new Response(JSON.stringify({ code: "UNAUTHORIZED", message: "missing refresh cookie" }), {
          status: 401,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(JSON.stringify({ code: "UNAUTHORIZED", message: "unauthorized" }), {
        status: 401,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    const unregister = registerAuthLifecycle({
      onSessionExpired: () => {
        expiredCalled++;
      },
    });

    try {
      await expect(fetchMyProfile(COOKIE_AUTH_TOKEN)).rejects.toThrow("unauthorized");
      expect(authHeadersSeen[0]).toBeNull();
      expect(expiredCalled).toBe(1);
    } finally {
      unregister();
    }
  });

  it("never triggers refresh recursion on login 401 failure", async () => {
    let refreshCalled = 0;

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/v1/iam/authn/me/refresh") {
        refreshCalled++;
      }
      return new Response(JSON.stringify({ code: "LOGIN_FAILED", message: "invalid credentials" }), {
        status: 401,
        headers: { "Content-Type": "application/json" },
      });
    }) as typeof fetch;

    await expect(loginWithPassword("admin", "wrong-password")).rejects.toThrow("invalid credentials");
    expect(refreshCalled).toBe(0);
  });
});
