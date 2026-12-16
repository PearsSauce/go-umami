import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";

const bundleCode = readFileSync(new URL("../dist/script.js", import.meta.url), "utf8");

interface RecordedRequest {
  url: string;
  body: Record<string, unknown>;
  headers: Record<string, string>;
}

interface MockObserverRecord {
  type: string;
  emit: (entries: Array<Record<string, unknown>>) => void;
}

interface MockEnvOptions {
  attrs?: Record<string, string>;
  href?: string;
  referrer?: string;
  doNotTrack?: string;
  globalPrivacyControl?: boolean;
  localStorageDisabled?: string | null;
  beforeSend?: (type: string, payload: Record<string, unknown>) => unknown;
  responseCacheToken?: string;
  navigationEntry?: Record<string, unknown>;
  enablePerformanceObserver?: boolean;
}

function runTracker(opts: MockEnvOptions = {}) {
  const requests: RecordedRequest[] = [];
  const parsed = new URL(opts.href ?? "https://app.example.com/pricing?utm_source=gh#plans");
  const attrs: Record<string, string> = {
    "data-website-id": "01950000-0000-7000-8000-000000000001",
    ...(opts.attrs ?? {}),
  };

  const docListeners: Record<string, Array<(ev: unknown) => void>> = {};
  const winListeners: Record<string, Array<(ev: unknown) => void>> = {};
  const storage = new Map<string, string>();
  if (opts.localStorageDisabled) {
    storage.set("umami.disabled", opts.localStorageDisabled);
  }

  const currentScript = {
    src: "https://analytics.example.com/script.js",
    getAttribute: (name: string) => attrs[name] ?? null,
  };

  const loc = {
    origin: parsed.origin,
    hostname: parsed.hostname,
    pathname: parsed.pathname,
    search: parsed.search,
    hash: parsed.hash,
  };

  const historyObj = {
    pushState: (_s: unknown, _t: string, nextUrl?: string | URL | null) => {
      if (nextUrl) {
        const u = new URL(String(nextUrl), loc.origin);
        loc.pathname = u.pathname;
        loc.search = u.search;
        loc.hash = u.hash;
      }
    },
    replaceState: (_s: unknown, _t: string, nextUrl?: string | URL | null) => {
      if (nextUrl) {
        const u = new URL(String(nextUrl), loc.origin);
        loc.pathname = u.pathname;
        loc.search = u.search;
        loc.hash = u.hash;
      }
    },
  };

  const documentObj = {
    currentScript,
    title: "Pricing Page",
    referrer: opts.referrer ?? "https://google.com/",
    readyState: "complete",
    visibilityState: "visible",
    addEventListener: (name: string, fn: (ev: unknown) => void) => {
      docListeners[name] = docListeners[name] ?? [];
      docListeners[name].push(fn);
    },
  };

  const observers: MockObserverRecord[] = [];
  const windowObj: Record<string, unknown> = {
    addEventListener: (name: string, fn: (ev: unknown) => void) => {
      winListeners[name] = winListeners[name] ?? [];
      winListeners[name].push(fn);
    },
  };
  if (opts.navigationEntry) {
    windowObj.performance = {
      getEntriesByType: (t: string) => (t === "navigation" ? [opts.navigationEntry] : []),
    };
  }
  if (opts.enablePerformanceObserver) {
    windowObj.PerformanceObserver = class {
      private cb: (list: { getEntries: () => Array<Record<string, unknown>> }) => void;
      constructor(cb: (list: { getEntries: () => Array<Record<string, unknown>> }) => void) {
        this.cb = cb;
      }
      observe(cfg: { type: string }) {
        observers.push({
          type: cfg.type,
          emit: (entries) => this.cb({ getEntries: () => entries }),
        });
      }
    };
  }
  if (opts.beforeSend && attrs["data-before-send"]) {
    windowObj[attrs["data-before-send"]] = opts.beforeSend;
  }

  const navigatorObj = {
    language: "zh-CN",
    doNotTrack: opts.doNotTrack ?? null,
    globalPrivacyControl: opts.globalPrivacyControl ?? false,
  };

  const screenObj = { width: 1440, height: 900 };
  const localStorageObj = {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
  };

  const fetchMock = async (url: string, init: { body: string; headers: Record<string, string> }) => {
    requests.push({
      url,
      body: JSON.parse(init.body) as Record<string, unknown>,
      headers: init.headers,
    });
    return {
      headers: {
        get: (h: string) =>
          h.toLowerCase() === "x-umami-cache" ? (opts.responseCacheToken ?? null) : null,
      },
    };
  };

  const runner = new Function(
    "window",
    "document",
    "location",
    "history",
    "navigator",
    "screen",
    "localStorage",
    "fetch",
    bundleCode,
  );
  runner(
    windowObj,
    documentObj,
    loc,
    historyObj,
    navigatorObj,
    screenObj,
    localStorageObj,
    fetchMock,
  );

  return {
    requests,
    windowObj: windowObj as {
      umami?: {
        track: (
          input?: string | Record<string, unknown> | ((p: Record<string, unknown>) => Record<string, unknown>),
          data?: Record<string, unknown>,
        ) => Promise<void> | void;
        identify: (
          idOrData?: string | Record<string, unknown>,
          data?: Record<string, unknown>,
        ) => Promise<void> | void;
        captureError: (err: unknown, meta?: Record<string, unknown>) => void;
      };
    },
    documentObj,
    historyObj,
    docListeners,
    winListeners,
    observers,
    localStorageObj,
  };
}

describe("tracker script.js official Umami parity", () => {
  test("auto-tracks pageview with tag, url filters, and SPA navigation", async () => {
    const env = runTracker({
      attrs: {
        "data-exclude-search": "true",
        "data-exclude-hash": "true",
        "data-tag": "launch-2026",
      },
      responseCacheToken: "cache-tok-1",
    });

    expect(env.requests).toHaveLength(1);
    expect(env.requests[0].url).toBe("https://analytics.example.com/api/send");
    expect(env.requests[0].body.type).toBe("event");
    expect(env.requests[0].body.payload.url).toBe("/pricing");
    expect(env.requests[0].body.payload.tag).toBe("launch-2026");

    await Promise.resolve();
    env.historyObj.pushState({}, "", "/checkout?plan=pro#summary");
    expect(env.requests).toHaveLength(2);
    expect(env.requests[1].body.payload.url).toBe("/checkout");
    expect(env.requests[1].body.payload.referrer).toBe("https://app.example.com/pricing");
    expect(env.requests[1].headers["x-umami-cache"]).toBe("cache-tok-1");
  });

  test("respects data-do-not-track, data-domains, and localStorage umami.disabled", () => {
    const dntBlocked = runTracker({
      attrs: { "data-do-not-track": "true" },
      doNotTrack: "1",
    });
    expect(dntBlocked.requests).toHaveLength(0);

    const domainBlocked = runTracker({
      attrs: { "data-domains": "prod.example.com,www.example.com" },
      href: "https://staging.example.com/",
    });
    expect(domainBlocked.requests).toHaveLength(0);

    const lsBlocked = runTracker({
      localStorageDisabled: "1",
    });
    expect(lsBlocked.requests).toHaveLength(0);

    const runtimeDisable = runTracker({ attrs: { "data-auto-track": "false" } });
    runtimeDisable.windowObj.umami?.track("before-disable");
    expect(runtimeDisable.requests).toHaveLength(1);
    runtimeDisable.localStorageObj.setItem("umami.disabled", "1");
    runtimeDisable.windowObj.umami?.track("after-disable");
    expect(runtimeDisable.requests).toHaveLength(1);
  });

  test("supports data-before-send mutation and cancellation", () => {
    const env = runTracker({
      attrs: {
        "data-auto-track": "false",
        "data-before-send": "umamiHook",
      },
      beforeSend: (_type, payload) => {
        if (payload.name === "drop-me") return false;
        return { ...payload, url: "/redacted" };
      },
    });

    env.windowObj.umami?.track("drop-me");
    expect(env.requests).toHaveLength(0);

    env.windowObj.umami?.track("keep-me", { tier: "pro" });
    expect(env.requests).toHaveLength(1);
    expect(env.requests[0].body.payload.url).toBe("/redacted");
    expect(env.requests[0].body.payload.name).toBe("keep-me");
    expect(env.requests[0].body.payload.data).toEqual({ tier: "pro" });
  });

  test("captures declarative data-umami-event and data-umami-event-* attributes on click", () => {
    const env = runTracker();
    expect(env.requests).toHaveLength(1);

    const buttonEl = {
      attributes: [
        { name: "data-umami-event", value: "cta-click" },
        { name: "data-umami-event-plan", value: "enterprise" },
        { name: "data-umami-event-position", value: "hero" },
      ],
      getAttribute: (name: string) => (name === "data-umami-event" ? "cta-click" : null),
      closest: (sel: string) => (sel === "[data-umami-event]" ? buttonEl : null),
    };
    const childSpan = {
      closest: (sel: string) => (sel === "[data-umami-event]" ? buttonEl : null),
    };

    for (const fn of env.docListeners.click ?? []) {
      fn({ target: childSpan });
    }

    expect(env.requests).toHaveLength(2);
    expect(env.requests[1].body.payload.name).toBe("cta-click");
    expect(env.requests[1].body.payload.data).toEqual({
      plan: "enterprise",
      position: "hero",
    });
  });

  test("supports umami.track callback and umami.identify", () => {
    const env = runTracker({ attrs: { "data-auto-track": "false" } });

    env.windowObj.umami?.track((props) => ({ ...props, name: "fn-event", data: { step: 2 } }));
    expect(env.requests).toHaveLength(1);
    expect(env.requests[0].body.payload.name).toBe("fn-event");
    expect(env.requests[0].body.payload.data).toEqual({ step: 2 });

    env.windowObj.umami?.identify("usr_42", { role: "owner" });
    expect(env.requests).toHaveLength(2);
    expect(env.requests[1].body.type).toBe("identify");
    expect(env.requests[1].body.payload.id).toBe("usr_42");
    expect(env.requests[1].body.payload.data).toEqual({ role: "owner" });

    env.windowObj.umami?.identify({ plan: "team" });
    expect(env.requests).toHaveLength(3);
    expect(env.requests[2].body.type).toBe("identify");
    expect((env.requests[2].body.payload as Record<string, unknown>).id).toBe("usr_42");
    expect((env.requests[2].body.payload as Record<string, unknown>).data).toEqual({ plan: "team" });
  });

  test("captures window errors, unhandled rejections, and manual captureError with dedupe & opt-out", () => {
    const env = runTracker({
      attrs: {
        "data-auto-track": "false",
        "data-release": "web@3.6.0",
        "data-environment": "production",
        "data-exclude-search": "true",
        "data-exclude-hash": "true",
      },
    });

    const err = new TypeError("Cannot read properties of undefined");
    for (const fn of env.winListeners.error ?? []) {
      fn({ error: err, filename: "https://app.example.com/assets/main.js", lineno: 10, colno: 5 });
      // 重复相同错误被去重抑制。
      fn({ error: err, filename: "https://app.example.com/assets/main.js", lineno: 10, colno: 5 });
      // 跨域不透明 Script error. 被忽略。
      fn({ message: "Script error.", filename: "", lineno: 0, colno: 0 });
      // 来自脚本自身 URL 的异常被忽略防自环。
      fn({ message: "self loop", filename: "https://analytics.example.com/script.js", lineno: 1, colno: 1 });
    }
    for (const fn of env.winListeners.unhandledrejection ?? []) {
      fn({ reason: "promise-timeout" });
    }
    env.windowObj.umami?.captureError(new RangeError("bad currency"), { step: "checkout" });

    expect(env.requests).toHaveLength(3);
    expect(env.requests[0].url).toBe("https://analytics.example.com/api/error");
    expect(env.requests[0].body.name).toBe("TypeError");
    expect(env.requests[0].body.url).toBe("/pricing");
    expect(env.requests[0].body.release).toBe("web@3.6.0");
    expect(env.requests[0].body.environment).toBe("production");

    expect(env.requests[1].body.name).toBe("UnhandledRejection");
    expect(env.requests[1].body.message).toBe("promise-timeout");

    expect(env.requests[2].body.name).toBe("RangeError");
    expect(env.requests[2].body.metadata).toEqual({ step: "checkout" });

    // 关闭自动错误捕获后不注册 window error/unhandledrejection 监听。
    const disabled = runTracker({ attrs: { "data-auto-track": "false", "data-track-errors": "false" } });
    expect(disabled.winListeners.error ?? []).toHaveLength(0);
    expect(disabled.winListeners.unhandledrejection ?? []).toHaveLength(0);
  });

  test("collects Core Web Vitals (TTFB/FCP/LCP/CLS/INP) and flushes once on hidden/pagehide", () => {
    const env = runTracker({
      attrs: {
        "data-auto-track": "false",
        "data-exclude-search": "true",
        "data-exclude-hash": "true",
      },
      navigationEntry: { type: "navigate", responseStart: 320.4, activationStart: 10 },
      enablePerformanceObserver: true,
    });

    const emitByType = (type: string, entries: Array<Record<string, unknown>>) => {
      for (const ob of env.observers.filter((o) => o.type === type)) {
        ob.emit(entries);
      }
    };

    emitByType("paint", [{ name: "first-contentful-paint", startTime: 940.6 }]);
    emitByType("largest-contentful-paint", [{ startTime: 1620.2 }, { startTime: 1980.7 }]);
    emitByType("layout-shift", [
      { startTime: 500, value: 0.03, hadRecentInput: false },
      { startTime: 900, value: 0.05, hadRecentInput: false },
      { startTime: 1100, value: 0.4, hadRecentInput: true },
    ]);
    emitByType("event", [
      { interactionId: 1, duration: 120 },
      { interactionId: 2, duration: 185.6 },
      { interactionId: 0, duration: 999 },
    ]);

    // 即使 SPA 发生跳转，首屏 CWV 仍锁定初始路径 /pricing。
    env.historyObj.pushState({}, "", "/other");

    env.documentObj.visibilityState = "hidden";
    for (const fn of env.docListeners.visibilitychange ?? []) fn({});
    // 再次触发 pagehide 不会重复发送。
    for (const fn of env.winListeners.pagehide ?? []) fn({});

    expect(env.requests).toHaveLength(1);
    expect(env.requests[0].url).toBe("https://analytics.example.com/api/vitals");
    expect(env.requests[0].body.url).toBe("/pricing");
    expect(env.requests[0].body.navigation_type).toBe("navigate");
    const metrics = env.requests[0].body.metrics as Array<{ metric: string; value: number }>;
    const map = Object.fromEntries(metrics.map((m) => [m.metric, m.value]));
    expect(map).toEqual({
      TTFB: 310,
      FCP: 941,
      LCP: 1981,
      CLS: 0.08,
      INP: 186,
    });

    const disabled = runTracker({
      attrs: { "data-auto-track": "false", "data-track-vitals": "false" },
      enablePerformanceObserver: true,
    });
    expect(disabled.observers).toHaveLength(0);
  });
});
