// 零依赖轻量采集脚本核心变体（Chrome 80+，gzip <= 2.2 KB，输出零 ESM export）。
// 对标 Umami 官方特性集：DNT、域名白名单、查询串/锚点过滤、tag、before-send 钩子、
// 声明式 data-umami-event* 点击埋点、umami.track 函数回调与 umami.identify 会话识别。
(function () {
  type Payload = Record<string, unknown>;
  type BeforeSendFn = (type: string, payload: Payload) => Payload | false | null | undefined;
  type UmamiGlobal = {
    track: (
      input?: string | Payload | ((props: Payload) => Payload),
      data?: Payload,
    ) => Promise<void> | void;
    identify: (idOrData?: string | Payload, data?: Payload) => Promise<void> | void;
  };

  const doc = document;
  const win = window as Window & {
    umami?: UmamiGlobal;
    doNotTrack?: string;
    [key: string]: unknown;
  };
  const nav = navigator as Navigator & {
    msDoNotTrack?: string;
    globalPrivacyControl?: boolean;
  };

  const el = doc.currentScript as HTMLScriptElement | null;
  if (!el) return;

  const attr = (name: string) => el.getAttribute(name) || "";
  const website = attr("data-website-id");
  if (!website) return;

  const hostUrl = (attr("data-host-url") || el.src.replace(/\/[^/]+$/, "")).replace(/\/$/, "");
  const endpoint = `${hostUrl}/api/send`;
  const autoTrack = attr("data-auto-track") !== "false";
  const dnt = attr("data-do-not-track") === "true";
  const excludeSearch = attr("data-exclude-search") === "true";
  const excludeHash = attr("data-exclude-hash") === "true";
  const tag = attr("data-tag");
  const beforeSendName = attr("data-before-send");
  const domainAttr = attr("data-domains");
  const domains = domainAttr
    ? domainAttr
        .split(",")
        .map((d) => d.trim().toLowerCase())
        .filter(Boolean)
    : [];

  const isDisabled = (): boolean => {
    try {
      if (localStorage.getItem("umami.disabled")) return true;
    } catch {
      // 隐私模式或禁用存储时忽略读取异常。
    }
    if (domains.length && !domains.includes(location.hostname.toLowerCase())) {
      return true;
    }
    if (dnt) {
      const flag = win.doNotTrack || nav.doNotTrack || nav.msDoNotTrack;
      if (flag === "1" || flag === "yes" || nav.globalPrivacyControl) return true;
    }
    return false;
  };

  const formatUrl = (): string =>
    location.pathname + (excludeSearch ? "" : location.search) + (excludeHash ? "" : location.hash);

  let cacheToken = "";
  let identity = "";
  let currentUrl = formatUrl();
  let currentRef = doc.referrer;

  const basePayload = (): Payload => {
    const p: Payload = {
      website,
      hostname: location.hostname,
      screen: `${screen.width}x${screen.height}`,
      language: nav.language,
      title: doc.title,
      url: currentUrl,
      referrer: currentRef,
    };
    if (tag) p.tag = tag;
    if (identity) p.id = identity;
    return p;
  };

  const send = (payload: Payload, type = "event"): Promise<void> | void => {
    if (isDisabled()) return;

    let finalPayload: Payload = payload;
    if (beforeSendName) {
      const hook = win[beforeSendName] as BeforeSendFn | undefined;
      if (typeof hook === "function") {
        const res = hook(type, payload);
        if (!res) return;
        finalPayload = res;
      }
    }

    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (cacheToken) headers["x-umami-cache"] = cacheToken;

    return fetch(endpoint, {
      method: "POST",
      body: JSON.stringify({ type, payload: finalPayload }),
      headers,
      keepalive: true,
    })
      .then((res) => {
        const nextToken = res.headers.get("x-umami-cache");
        if (nextToken) cacheToken = nextToken;
      })
      .catch(() => {
        // 采集上报失败不得影响宿主站点主流程。
      });
  };

  const track = (
    input?: string | Payload | ((props: Payload) => Payload),
    data?: Payload,
  ): Promise<void> | void => {
    const base = basePayload();
    if (typeof input === "string") {
      return send(data ? { ...base, name: input, data } : { ...base, name: input });
    }
    if (typeof input === "function") {
      const next = input(base);
      return next ? send(next) : undefined;
    }
    if (input && typeof input === "object") {
      return send({ ...base, ...input });
    }
    return send(base);
  };

  const identify = (idOrData?: string | Payload, data?: Payload): Promise<void> | void => {
    if (typeof idOrData === "string") {
      identity = idOrData;
      const payload: Payload = { ...basePayload(), id: idOrData };
      if (data && typeof data === "object") payload.data = data;
      return send(payload, "identify");
    }
    if (idOrData && typeof idOrData === "object") {
      return send({ ...basePayload(), data: idOrData }, "identify");
    }
  };

  win.umami = { track, identify };

  if (autoTrack) {
    const handleNav = () => {
      const nextUrl = formatUrl();
      if (nextUrl === currentUrl) return;
      currentRef = location.origin + currentUrl;
      currentUrl = nextUrl;
      track();
    };
    const origPush = history.pushState.bind(history);
    const origReplace = history.replaceState.bind(history);
    history.pushState = (...args) => {
      origPush(...args);
      handleNav();
    };
    history.replaceState = (...args) => {
      origReplace(...args);
      handleNav();
    };
    win.addEventListener("popstate", handleNav);

    const EVENT_PREFIX = "data-umami-event-";
    doc.addEventListener(
      "click",
      (ev) => {
        const rawTarget = ev.target as Element | null;
        const target =
          rawTarget && typeof rawTarget.closest === "function"
            ? rawTarget.closest("[data-umami-event]")
            : null;
        if (!target) return;
        const eventName = target.getAttribute("data-umami-event");
        if (!eventName) return;
        const eventData: Payload = {};
        let hasData = false;
        for (const a of Array.from(target.attributes)) {
          if (a.name.startsWith(EVENT_PREFIX)) {
            const key = a.name.slice(EVENT_PREFIX.length);
            if (key) {
              eventData[key] = a.value;
              hasData = true;
            }
          }
        }
        track(eventName, hasData ? eventData : undefined);
      },
      true,
    );

    if (doc.readyState === "complete") {
      track();
    } else {
      win.addEventListener("load", () => track(), { once: true });
    }
  }
})();
