import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";

const bundleCode = readFileSync(new URL("../dist/script.js", import.meta.url), "utf8");

interface RecordedRequest {
  url: string;
  body: { type: string; payload: Record<string, unknown> };
  headers: Record<string, string>;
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
    addEventListener: (name: string, fn: (ev: unknown) => void) => {
      docListeners[name] = docListeners[name] ?? [];
      docListeners[name].push(fn);
    },
  };

  const windowObj: Record<string, unknown> = {
    addEventListener: (name: string, fn: (ev: unknown) => void) => {
      winListeners[name] = winListeners[name] ?? [];
      winListeners[name].push(fn);
    },
  };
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
      body: JSON.parse(init.body) as { type: string; payload: Record<string, unknown> },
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
      };
    },
    historyObj,
    docListeners,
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
    expect(env.requests[2].body.payload.id).toBe("usr_42");
    expect(env.requests[2].body.payload.data).toEqual({ plan: "team" });
  });
});
