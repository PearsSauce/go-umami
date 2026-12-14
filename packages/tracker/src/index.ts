// 零依赖轻量采集脚本核心变体（Chrome 80+，gzip <= 2.2 KB，输出零 ESM export）。
(function () {
  const doc = document;
  const win = window as Window & {
    umami?: { track: (name?: string | Record<string, unknown>, data?: Record<string, unknown>) => void };
  };
  const el = doc.currentScript as HTMLScriptElement | null;
  if (!el) return;

  const website = el.getAttribute("data-website-id") || "";
  if (!website) return;

  const hostUrl = (el.getAttribute("data-host-url") || el.src.replace(/\/[^/]+$/, "")).replace(/\/$/, "");
  const endpoint = `${hostUrl}/api/send`;
  const autoTrack = el.getAttribute("data-auto-track") !== "false";
  let cacheToken = "";
  let currentUrl = location.pathname + location.search;
  let currentRef = doc.referrer;

  const basePayload = () => ({
    website,
    hostname: location.hostname,
    screen: `${screen.width}x${screen.height}`,
    language: navigator.language,
    title: doc.title,
    url: currentUrl,
    referrer: currentRef,
  });

  const send = (payload: Record<string, unknown>, type = "event") => {
    const body = JSON.stringify({ type, payload });
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (cacheToken) headers["x-umami-cache"] = cacheToken;
    fetch(endpoint, { method: "POST", body, headers, keepalive: true })
      .then((res) => {
        const nextToken = res.headers.get("x-umami-cache");
        if (nextToken) cacheToken = nextToken;
      })
      .catch(() => {
        // 采集上报失败不得影响宿主站点主流程。
      });
  };

  const track = (input?: string | Record<string, unknown>, data?: Record<string, unknown>) => {
    if (typeof input === "string") {
      send({ ...basePayload(), name: input, data });
      return;
    }
    if (input && typeof input === "object") {
      send({ ...basePayload(), ...input });
      return;
    }
    send(basePayload());
  };

  win.umami = { track };

  if (autoTrack) {
    const handleNav = () => {
      const nextUrl = location.pathname + location.search;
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
    if (doc.readyState === "complete") {
      track();
    } else {
      win.addEventListener("load", () => track(), { once: true });
    }
  }
})();
