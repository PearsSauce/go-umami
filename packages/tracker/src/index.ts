// 零依赖轻量采集脚本核心变体（Chrome 80+，gzip <= 2.2 KB，输出零 ESM export）。
// 集成页面访问/自定义事件（/api/send）、前端未处理异常（/api/error）与 Core Web Vitals（/api/vitals）。
type Payload = Record<string, unknown>;
type BeforeSendFn = (type: string, payload: Payload) => Payload | false | null | undefined;
type PerfEntryLike = PerformanceEntry & {
  value?: number;
  hadRecentInput?: boolean;
  interactionId?: number;
  duration?: number;
  responseStart?: number;
  activationStart?: number;
  type?: string;
};
type PerfObserverCtor = new (
  cb: (list: { getEntries: () => PerfEntryLike[] }) => void,
) => { observe: (opts: Record<string, unknown>) => void };

const doc = document;
const win = window as Window & {
  umami?: {
    track: (input?: string | Payload | ((props: Payload) => Payload), data?: Payload) => Promise<void> | void;
    identify: (idOrData?: string | Payload, data?: Payload) => Promise<void> | void;
    captureError: (err: unknown, meta?: Payload) => void;
  };
  doNotTrack?: string;
  PerformanceObserver?: PerfObserverCtor;
  performance?: { getEntriesByType?: (t: string) => PerfEntryLike[] };
  [key: string]: unknown;
};
const nav = navigator as Navigator & { msDoNotTrack?: string; globalPrivacyControl?: boolean };
const el = doc.currentScript as HTMLScriptElement | null;
const attr = (k: string) => el?.getAttribute(`data-${k}`) || "";
const website = attr("website-id");

if (el && website) {
  const hostUrl = (attr("host-url") || el.src.replace(/\/[^/]+$/, "")).replace(/\/$/, "");
  const autoTrack = attr("auto-track") !== "false";
  const trackErrors = attr("track-errors") !== "false";
  const trackVitals = attr("track-vitals") !== "false";
  const dnt = attr("do-not-track") === "true";
  const excludeSearch = attr("exclude-search") === "true";
  const excludeHash = attr("exclude-hash") === "true";
  const tag = attr("tag") || undefined;
  const release = attr("release") || undefined;
  const environment = attr("environment") || undefined;
  const beforeSendName = attr("before-send");
  const domains = attr("domains")
    .split(",")
    .map((d) => d.trim().toLowerCase())
    .filter(Boolean);

  const round = Math.round;
  const stringify = JSON.stringify;
  const isObj = (v: unknown): v is Payload => !!v && typeof v === "object";
  const listen = (t: { addEventListener: Function }, ev: string, fn: Function, opt?: unknown) =>
    t.addEventListener(ev, fn, opt);

  const isDisabled = (): boolean => {
    try {
      if (localStorage.getItem("umami.disabled")) return true;
    } catch {}
    if (domains.length && !domains.includes(location.hostname.toLowerCase())) return true;
    if (dnt) {
      const f = win.doNotTrack || nav.doNotTrack || nav.msDoNotTrack;
      if (f === "1" || f === "yes" || nav.globalPrivacyControl) return true;
    }
    return false;
  };

  const formatUrl = (): string =>
    location.pathname + (excludeSearch ? "" : location.search) + (excludeHash ? "" : location.hash);

  let cacheToken = "";
  let identity: string | undefined;
  let currentUrl = formatUrl();
  let currentRef = doc.referrer;

  const post = (path: string, body: unknown, cache?: string, onRes?: (r: Response) => void) => {
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (cache) headers["x-umami-cache"] = cache;
    return fetch(`${hostUrl}/api/${path}`, {
      method: "POST",
      body: stringify(body),
      headers,
      keepalive: true,
    })
      .then((r) => onRes?.(r))
      .catch(() => {});
  };

  const basePayload = (): Payload => ({
    website,
    hostname: location.hostname,
    screen: `${screen.width}x${screen.height}`,
    language: nav.language,
    title: doc.title,
    url: currentUrl,
    referrer: currentRef,
    tag,
    id: identity,
  });

  const send = (payload: Payload, type = "event"): Promise<void> | void => {
    if (isDisabled()) return;
    let finalPayload = payload;
    if (beforeSendName) {
      const hook = win[beforeSendName] as BeforeSendFn | undefined;
      if (typeof hook === "function") {
        const res = hook(type, payload);
        if (!res) return;
        finalPayload = res;
      }
    }
    return post("send", { type, payload: finalPayload }, cacheToken, (r) => {
      const t = r.headers.get("x-umami-cache");
      if (t) cacheToken = t;
    });
  };

  const track = (input?: string | Payload | ((props: Payload) => Payload), data?: Payload) => {
    const base = basePayload();
    if (typeof input === "string") return send({ ...base, name: input, data });
    if (typeof input === "function") {
      const next = input(base);
      return next ? send(next) : undefined;
    }
    return send(isObj(input) ? { ...base, ...input } : base);
  };

  const identify = (idOrData?: string | Payload, data?: Payload) => {
    if (typeof idOrData === "string") {
      identity = idOrData;
      return send({ ...basePayload(), id: idOrData, data: isObj(data) ? data : undefined }, "identify");
    }
    if (isObj(idOrData)) return send({ ...basePayload(), data: idOrData }, "identify");
  };

  // 前端错误监控：单页上限 10 条并按类型+消息去重，屏蔽无堆栈的跨域不透明 Script error。
  let errCount = 0;
  const seenErrs: Record<string, 1> = {};

  const sendError = (name: string, message: string, stack: string, meta?: Payload) => {
    if (isDisabled() || errCount >= 10) return;
    const msg = (message || "").trim();
    const stk = (stack || "").trim();
    if ((!msg && !stk) || (!stk && msg.toLowerCase().startsWith("script error"))) return;
    const key = `${name}:${msg.slice(0, 200)}`;
    if (seenErrs[key]) return;
    seenErrs[key] = 1;
    errCount++;
    post("error", {
      website,
      url: formatUrl(),
      name: name || "Error",
      message: msg,
      stack: stk,
      release,
      environment,
      metadata: isObj(meta) ? meta : undefined,
    });
  };

  const captureError = (err: unknown, meta?: Payload) => {
    try {
      if (isObj(err)) {
        const stack = (err.stack as string) || "";
        sendError((err.name as string) || "Error", (err.message as string) || (stack ? "" : stringify(err)), stack, meta);
      } else if (err != null) {
        sendError("Error", String(err), "", meta);
      }
    } catch {}
  };

  win.umami = { track, identify, captureError };

  if (trackErrors) {
    listen(win, "error", (ev: ErrorEvent) => {
      try {
        if (el.src && ev.filename === el.src) return;
        if (ev.error) captureError(ev.error);
        else if (ev.message) sendError("Error", ev.message, ev.filename ? `${ev.filename}:${ev.lineno || 0}:${ev.colno || 0}` : "");
      } catch {}
    });
    listen(win, "unhandledrejection", (ev: PromiseRejectionEvent) => {
      try {
        const r = ev.reason;
        if (isObj(r) && ("message" in r || "stack" in r)) captureError(r);
        else if (r != null) sendError("UnhandledRejection", typeof r === "string" ? r : stringify(r), "");
      } catch {}
    });
  }

  // Core Web Vitals 真实采集（TTFB / FCP / LCP / CLS / INP），页面隐藏或离开时合并上报一次。
  if (trackVitals) {
    const vitalsUrl = currentUrl;
    const vitals: Record<string, number> = {};
    let navType = "navigate";
    let vitalsSent = 0;

    const readNav = () => {
      try {
        const n = win.performance?.getEntriesByType?.("navigation")?.[0];
        if (!n) return;
        if (n.type) navType = n.type;
        const t = (n.responseStart || 0) - (n.activationStart || 0);
        if (t > 0 && t <= 3e5) vitals.TTFB = round(t);
      } catch {}
    };
    readNav();

    const PO = win.PerformanceObserver;
    if (typeof PO === "function") {
      const obs = (type: string, fn: (e: PerfEntryLike) => void, extra?: Record<string, unknown>) => {
        try {
          new PO((l) => {
            for (const e of l.getEntries()) fn(e);
          }).observe({ type, buffered: true, ...extra });
          return 1;
        } catch {
          return 0;
        }
      };
      obs("paint", (e) => {
        if (e.name === "first-contentful-paint") vitals.FCP = round(e.startTime);
      });
      obs("largest-contentful-paint", (e) => {
        vitals.LCP = round(e.startTime);
      });
      let clsMax = 0;
      let clsWin = 0;
      let clsStart = 0;
      let clsPrev = 0;
      if (
        obs("layout-shift", (e) => {
          if (e.hadRecentInput) return;
          const v = e.value || 0;
          clsWin = clsWin && e.startTime - clsPrev < 1e3 && e.startTime - clsStart < 5e3 ? clsWin + v : ((clsStart = e.startTime), v);
          clsPrev = e.startTime;
          if (clsWin > clsMax) vitals.CLS = round((clsMax = clsWin) * 1e4) / 1e4;
        })
      ) {
        vitals.CLS = 0;
      }
      let inpMax = 0;
      obs(
        "event",
        (e) => {
          if (e.interactionId && (e.duration || 0) > inpMax) vitals.INP = round((inpMax = e.duration || 0));
        },
        { durationThreshold: 40 },
      );
    }

    const flushVitals = () => {
      if (vitalsSent || isDisabled()) return;
      if (vitals.TTFB == null) readNav();
      const metrics: Array<{ metric: string; value: number }> = [];
      for (const metric in vitals) metrics.push({ metric, value: vitals[metric] });
      if (!metrics.length) return;
      vitalsSent = 1;
      post("vitals", { website, url: vitalsUrl, navigation_type: navType, metrics });
    };

    listen(doc, "visibilitychange", () => {
      if (doc.visibilityState === "hidden") flushVitals();
    });
    listen(win, "pagehide", flushVitals);
  }

  if (autoTrack) {
    const handleNav = () => {
      const nextUrl = formatUrl();
      if (nextUrl === currentUrl) return;
      currentRef = location.origin + currentUrl;
      currentUrl = nextUrl;
      track();
    };
    for (const m of ["pushState", "replaceState"] as const) {
      const orig = history[m].bind(history);
      history[m] = (...args: Parameters<History["pushState"]>) => {
        orig(...args);
        handleNav();
      };
    }
    listen(win, "popstate", handleNav);

    const EVENT_PREFIX = "data-umami-event-";
    listen(
      doc,
      "click",
      (ev: MouseEvent) => {
        const target = (ev.target as Element | null)?.closest?.("[data-umami-event]");
        const eventName = target?.getAttribute("data-umami-event");
        if (!target || !eventName) return;
        const eventData: Payload = {};
        let hasData = 0;
        for (const a of target.attributes as unknown as Array<{ name: string; value: string }>) {
          if (a.name.startsWith(EVENT_PREFIX)) {
            const key = a.name.slice(EVENT_PREFIX.length);
            if (key) {
              eventData[key] = a.value;
              hasData = 1;
            }
          }
        }
        track(eventName, hasData ? eventData : undefined);
      },
      true,
    );

    if (doc.readyState === "complete") track();
    else listen(win, "load", () => track(), { once: true });
  }
}
