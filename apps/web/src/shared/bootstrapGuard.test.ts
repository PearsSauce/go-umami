import { describe, expect, it, vi } from "vitest";

import {
  installChunkPreloadRecovery,
  type PreloadEventLike,
  type PreloadEventTargetLike,
  resolveCanonicalHTTPSUpgrade,
  shouldReloadOnChunkPreloadError,
  type UpgradeStorageLike,
} from "./bootstrapGuard";

function createMemoryStorage(): UpgradeStorageLike {
  const map = new Map<string, string>();
  return {
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => {
      map.set(key, value);
    },
  };
}

function createFakeEventTarget(): PreloadEventTargetLike & { dispatch(type: string, event: PreloadEventLike): void } {
  const listeners = new Map<string, Set<(event: PreloadEventLike) => void>>();
  return {
    addEventListener(type, listener) {
      let set = listeners.get(type);
      if (!set) {
        set = new Set();
        listeners.set(type, set);
      }
      set.add(listener);
    },
    removeEventListener(type, listener) {
      listeners.get(type)?.delete(listener);
    },
    dispatch(type, event) {
      for (const listener of listeners.get(type) ?? []) {
        listener(event);
      }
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

describe("installChunkPreloadRecovery", () => {
  it("reloads once on concurrent preload errors and prevents default to avoid error flash", () => {
    const storage = createMemoryStorage();
    const target = createFakeEventTarget();
    const reload = vi.fn();
    let nowMs = 50_000;

    const cleanup = installChunkPreloadRecovery(target, storage, reload, () => nowMs);
    const ev1 = { preventDefault: vi.fn() };
    const ev2 = { preventDefault: vi.fn() };
    target.dispatch("vite:preloadError", ev1);
    target.dispatch("vite:preloadError", ev2);

    expect(reload).toHaveBeenCalledTimes(1);
    expect(ev1.preventDefault).toHaveBeenCalledTimes(1);
    expect(ev2.preventDefault).toHaveBeenCalledTimes(1);
    cleanup();
  });

  it("suppresses auto-reload during 15s cooldown across page loads and recovers after cooldown", () => {
    const storage = createMemoryStorage();
    const reload1 = vi.fn();
    const target1 = createFakeEventTarget();
    const cleanup1 = installChunkPreloadRecovery(target1, storage, reload1, () => 100_000);
    target1.dispatch("vite:preloadError", { preventDefault: vi.fn() });
    expect(reload1).toHaveBeenCalledTimes(1);
    cleanup1();

    // 模拟刷新后 5 秒内再次遇到分片失败：进入冷却期，不自动刷新且不吞掉事件，交由 ErrorBoundary 兜底。
    const reload2 = vi.fn();
    const target2 = createFakeEventTarget();
    const evCooldown = { preventDefault: vi.fn() };
    const cleanup2 = installChunkPreloadRecovery(target2, storage, reload2, () => 105_000);
    target2.dispatch("vite:preloadError", evCooldown);
    expect(reload2).not.toHaveBeenCalled();
    expect(evCooldown.preventDefault).not.toHaveBeenCalled();
    cleanup2();

    // 超过 15 秒冷却窗后再次发版可重新自动刷新。
    const reload3 = vi.fn();
    const target3 = createFakeEventTarget();
    const evRecovered = { preventDefault: vi.fn() };
    const cleanup3 = installChunkPreloadRecovery(target3, storage, reload3, () => 116_000);
    target3.dispatch("vite:preloadError", evRecovered);
    expect(reload3).toHaveBeenCalledTimes(1);
    expect(evRecovered.preventDefault).toHaveBeenCalledTimes(1);
    cleanup3();
  });

  it("falls back safely without reloading when sessionStorage is unavailable or throws", () => {
    const throwingStorage: UpgradeStorageLike = {
      getItem: () => {
        throw new Error("storage blocked");
      },
      setItem: () => {
        throw new Error("storage blocked");
      },
    };
    expect(shouldReloadOnChunkPreloadError(null, 1000)).toBe(false);
    expect(shouldReloadOnChunkPreloadError(throwingStorage, 1000)).toBe(false);

    const target = createFakeEventTarget();
    const reload = vi.fn();
    const ev = { preventDefault: vi.fn() };
    const cleanup = installChunkPreloadRecovery(target, throwingStorage, reload, () => 1000);
    target.dispatch("vite:preloadError", ev);
    expect(reload).not.toHaveBeenCalled();
    expect(ev.preventDefault).not.toHaveBeenCalled();
    cleanup();
  });
});
