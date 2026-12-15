import { describe, expect, it } from "vitest";

import { resolveCanonicalHTTPSUpgrade, type UpgradeStorageLike } from "./bootstrapGuard";

function createMemoryStorage(): UpgradeStorageLike {
  const map = new Map<string, string>();
  return {
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => {
      map.set(key, value);
    },
  };
}

describe("resolveCanonicalHTTPSUpgrade", () => {
  it("upgrades http document to https when server confirmed https transport", () => {
    const storage = createMemoryStorage();
    const target = resolveCanonicalHTTPSUpgrade(
      "https",
      {
        protocol: "http:",
        host: "tj.tqq.me",
        pathname: "/login",
        search: "?from=qq",
        hash: "#top",
      },
      storage,
      10000,
    );
    expect(target).toBe("https://tj.tqq.me/login?from=qq#top");

    // 5 秒内重复触发不循环跳转。
    const suppressed = resolveCanonicalHTTPSUpgrade(
      "https",
      {
        protocol: "http:",
        host: "tj.tqq.me",
        pathname: "/login",
        search: "",
        hash: "",
      },
      storage,
      12000,
    );
    expect(suppressed).toBeNull();
  });

  it("does not redirect when already on https or when served over plain http", () => {
    const storage = createMemoryStorage();
    expect(
      resolveCanonicalHTTPSUpgrade(
        null,
        { protocol: "http:", host: "127.0.0.1:8080", pathname: "/", search: "", hash: "" },
        storage,
        10000,
      ),
    ).toBeNull();
    expect(
      resolveCanonicalHTTPSUpgrade(
        "https",
        { protocol: "https:", host: "tj.tqq.me", pathname: "/", search: "", hash: "" },
        storage,
        10000,
      ),
    ).toBeNull();
  });
});
